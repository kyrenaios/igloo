package ig

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"igloo/internal/backend"
)

// The client library retries failed requests up to five times unless the error
// contains this text, and a refused request must not be retried.
const noRetry = "error from client: "

type refusedError struct{ err error }

func (e refusedError) Error() string { return noRetry + e.err.Error() }
func (e refusedError) Unwrap() error { return e.err }

var errCap = errors.New("hourly request limit reached")

const maxServerErrors = 3

// guard is the single queue every request to Instagram goes through. It spaces
// requests out, caps them per hour, and stops for good on any sign of trouble.
type guard struct {
	next   http.RoundTripper
	gap    time.Duration
	cap    int
	onTrip func(reason, link string)
	save   func([]time.Time)

	turn chan struct{} // held while a request is waiting its turn or in flight

	mu      sync.Mutex
	sent    []time.Time
	tripped bool
	errors  int
}

func newGuard(gap time.Duration, limit int, sent []time.Time) *guard {
	return &guard{gap: gap, cap: limit, sent: sent, turn: make(chan struct{}, 1)}
}

// isCDN reports whether the host only serves static files and media.
func isCDN(host string) bool {
	host = strings.ToLower(host)
	for _, domain := range []string{"cdninstagram.com", "fbcdn.net", "fbsbx.com"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

func (g *guard) prune(now time.Time) {
	i := 0
	for i < len(g.sent) && now.Sub(g.sent[i]) >= time.Hour {
		i++
	}
	g.sent = g.sent[i:]
}

func (g *guard) stats() (used, limit int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.prune(time.Now())
	return len(g.sent), g.cap
}

func (g *guard) stopped() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.tripped
}

// trip refuses all further requests until the app is restarted.
func (g *guard) trip(reason, link string) {
	g.mu.Lock()
	already := g.tripped
	g.tripped = true
	g.mu.Unlock()
	if !already && g.onTrip != nil {
		g.onTrip(reason, link)
	}
}

// admit reserves a slot, returning how long to wait before sending.
func (g *guard) admit(now time.Time) (time.Duration, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.tripped {
		return 0, refusedError{backend.ErrStopped}
	}
	g.prune(now)
	if len(g.sent) >= g.cap {
		return 0, refusedError{fmt.Errorf("%w (%d); try again at %s", errCap, g.cap, g.sent[0].Add(time.Hour).Format("15:04"))}
	}
	if len(g.sent) == 0 {
		return 0, nil
	}
	gap := g.gap + rand.N(g.gap/2+1)
	return max(0, gap-now.Sub(g.sent[len(g.sent)-1])), nil
}

func (g *guard) RoundTrip(req *http.Request) (*http.Response, error) {
	if isCDN(req.URL.Hostname()) {
		return g.next.RoundTrip(req)
	}
	ctx := req.Context()
	select {
	case g.turn <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-g.turn }()

	wait, err := g.admit(time.Now())
	if err != nil {
		return nil, err
	}
	if err = sleep(ctx, wait); err != nil {
		return nil, err
	}
	g.mu.Lock()
	if g.tripped {
		g.mu.Unlock()
		return nil, refusedError{backend.ErrStopped}
	}
	g.sent = append(g.sent, time.Now())
	sent := append([]time.Time(nil), g.sent...)
	g.mu.Unlock()
	if g.save != nil {
		g.save(sent)
	}
	resp, err := g.next.RoundTrip(req)
	if err == nil {
		g.inspect(resp)
	}
	return resp, err
}

func (g *guard) inspect(resp *http.Response) {
	g.mu.Lock()
	if resp.StatusCode >= 500 {
		g.errors++
	} else {
		g.errors = 0
	}
	tooMany := g.errors >= maxServerErrors
	g.mu.Unlock()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		g.trip("Instagram says you're sending too many requests. Wait a few hours before trying again.", "")
	case tooMany:
		g.trip("Instagram's servers keep returning errors.", "")
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		if loc, err := resp.Location(); err == nil {
			if reason := redirectProblem(loc); reason != "" {
				g.trip(reason, "https://www.instagram.com/")
			}
		}
	}
}

// redirectProblem explains redirects that mean the account needs attention.
func redirectProblem(u *url.URL) string {
	path := "/" + strings.Trim(u.Path, "/") + "/"
	switch {
	case strings.Contains(path, "/challenge/"), strings.Contains(path, "/checkpoint/"),
		strings.Contains(path, "/auth_platform/"), strings.HasPrefix(path, "/accounts/scraping_warning/"),
		strings.HasPrefix(path, "/accounts/update_risky_contactpoint/"):
		return "Instagram wants you to confirm it's you. Open Instagram in your browser and follow the steps there."
	case strings.HasPrefix(path, "/accounts/suspended/"):
		return "Instagram says this account is suspended."
	case strings.HasPrefix(path, "/consent/"), strings.HasPrefix(path, "/privacy/consent/"), strings.HasPrefix(path, "/terms/unblock/"):
		return "Instagram wants you to accept new terms. Open Instagram in your browser to review them."
	case strings.HasPrefix(path, "/accounts/login/"), strings.HasPrefix(path, "/login.php/"):
		return "Your Instagram session has ended. Import fresh cookies to log in again."
	}
	return ""
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
