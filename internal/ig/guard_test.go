package ig

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"igloo/internal/backend"
)

type fakeNet struct {
	mu       sync.Mutex
	times    []time.Time
	inFlight atomic.Int32
	overlap  atomic.Bool
	answer   func(n int) *http.Response
}

func response(status int, location string) *http.Response {
	r := &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}
	if location != "" {
		r.Header.Set("Location", location)
	}
	return r
}

func (f *fakeNet) RoundTrip(req *http.Request) (*http.Response, error) {
	if f.inFlight.Add(1) > 1 {
		f.overlap.Store(true)
	}
	defer f.inFlight.Add(-1)
	time.Sleep(100 * time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.times = append(f.times, time.Now())
	r := response(200, "")
	if f.answer != nil {
		r = f.answer(len(f.times))
	}
	r.Request = req
	return r, nil
}

func get(g *guard, url string) error {
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	_, err := g.RoundTrip(req)
	return err
}

const api = "https://www.instagram.com/api/graphql"

func TestGuardSpacesConcurrentRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		net := &fakeNet{}
		g := newGuard(time.Second, 100, nil)
		g.next = net
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				if err := get(g, api); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if net.overlap.Load() {
			t.Error("requests overlapped")
		}
		for i := 1; i < len(net.times); i++ {
			if d := net.times[i].Sub(net.times[i-1]); d < time.Second {
				t.Errorf("requests %d and %d were only %s apart", i-1, i, d)
			}
		}
	})
}

func TestGuardHourlyCapSurvivesRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var saved []time.Time
		g := newGuard(time.Second, 3, nil)
		g.next, g.save = &fakeNet{}, func(s []time.Time) { saved = s }
		for range 3 {
			if err := get(g, api); err != nil {
				t.Fatal(err)
			}
		}
		net := &fakeNet{}
		g = newGuard(time.Second, 3, saved)
		g.next = net
		err := get(g, api)
		if !errors.Is(err, errCap) || !strings.Contains(err.Error(), noRetry) {
			t.Fatalf("want a non-retryable cap error, got %v", err)
		}
		if len(net.times) != 0 {
			t.Fatal("a request got through over the cap")
		}
		time.Sleep(time.Hour)
		if err = get(g, api); err != nil {
			t.Fatalf("cap should have cleared: %v", err)
		}
	})
}

func TestGuardStopsForGood(t *testing.T) {
	for name, answer := range map[string]*http.Response{
		"rate limit": response(429, ""),
		"challenge":  response(302, "https://www.instagram.com/challenge/?next=/"),
		"logged out": response(302, "/accounts/login/?next=%2Fdirect"),
		"suspended":  response(302, "https://www.instagram.com/accounts/suspended/"),
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				net := &fakeNet{answer: func(int) *http.Response { return answer }}
				trips := 0
				g := newGuard(time.Second, 100, nil)
				g.next, g.onTrip = net, func(string, string) { trips++ }
				_ = get(g, api)
				// Including requests that were already waiting.
				var wg sync.WaitGroup
				for range 5 {
					wg.Go(func() {
						if err := get(g, api); !errors.Is(err, backend.ErrStopped) || !strings.Contains(err.Error(), noRetry) {
							t.Errorf("got %v", err)
						}
					})
				}
				wg.Wait()
				time.Sleep(48 * time.Hour)
				if err := get(g, api); !errors.Is(err, backend.ErrStopped) {
					t.Errorf("restarted by itself: %v", err)
				}
				if len(net.times) != 1 || trips != 1 {
					t.Errorf("%d requests, %d trips", len(net.times), trips)
				}
			})
		})
	}
}

func TestGuardServerErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		net := &fakeNet{answer: func(n int) *http.Response {
			if n == 3 {
				return response(200, "") // a success resets the count
			}
			return response(503, "")
		}}
		g := newGuard(time.Second, 100, nil)
		g.next = net
		for range 20 {
			_ = get(g, api)
		}
		if len(net.times) != 6 {
			t.Errorf("sent %d requests, want 6", len(net.times))
		}
	})
}

func TestGuardCancelledWhileWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		net := &fakeNet{}
		g := newGuard(10*time.Second, 100, nil)
		g.next = net
		_ = get(g, api)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, api, nil)
		if _, err := g.RoundTrip(req); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		if len(net.times) != 1 {
			t.Fatal("cancelled request was sent")
		}
	})
}

func TestIsCDN(t *testing.T) {
	for host, want := range map[string]bool{
		"scontent-ams2-1.cdninstagram.com": true, "video.xx.fbcdn.net": true, "static.cdninstagram.com": true,
		"www.instagram.com": false, "evilfbcdn.net": false, "fbcdn.net.evil.com": false, "rupload.facebook.com": false,
	} {
		if isCDN(host) != want {
			t.Errorf("isCDN(%q) = %v", host, !want)
		}
	}
}
