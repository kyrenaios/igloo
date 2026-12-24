package ig

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mau.fi/mautrix-meta/pkg/instameow"

	"igloo/internal/backend"
	"igloo/internal/model"
	"igloo/internal/store"
)

const testPage = `<html><script type="application/json">{"require":[["ScheduledServerJS","handle",null,[{"__bbox":{"define":[
["CurrentUserInitialData",[],{"NON_FACEBOOK_USER_ID":"178","IG_USER_EIMU":"999","APP_ID":"936619743392459"},1],
["PolarisViewer",[],{"data":{"id":"55","fbid":"178","full_name":"Test Person","username":"tester"},"id":"55"},2]
]}}]]]}</script></html>`

const testInbox = `{"data":{"get_slide_mailbox_for_iris_subscription":{"iris_inactive_subscription_uq_seq_id":"42","threads_by_folder":{"edges":[
{"node":{"as_ig_direct_thread":{"id":"t1","thread_key":"7","thread_title":"Hello","users":[]}}}],"page_info":{"has_next_page":false}}}}}`

// site pretends to be Instagram.
type site struct {
	mu    sync.Mutex
	paths []string
	page  func(*http.Request) (*http.Response, error)
}

func (s *site) RoundTrip(req *http.Request) (*http.Response, error) {
	s.mu.Lock()
	s.paths = append(s.paths, req.Method+" "+req.URL.Path)
	s.mu.Unlock()
	if s.page != nil {
		r, err := s.page(req)
		if r != nil {
			r.Request = req
		}
		return r, err
	}
	r := response(200, "")
	r.Request = req
	body := testInbox
	if req.Method == http.MethodGet {
		body = testPage
		r.Header.Add("Set-Cookie", "csrftoken=ROTATED; Domain=.instagram.com; Path=/")
	}
	r.Body = io.NopCloser(strings.NewReader(body))
	return r, nil
}

func (s *site) take() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.paths
	s.paths = nil
	return p
}

type live struct {
	*Backend
	site  *site
	conns chan struct{}
	log   *bytes.Buffer
	mu    sync.Mutex
	seen  []backend.Event
}

func startLive(t *testing.T, dir string, st *store.Store, s *site) (*live, error) {
	l := &live{site: s, conns: make(chan struct{}, 10), log: &bytes.Buffer{}}
	b, err := New(Options{
		StateDir: dir, MediaDir: filepath.Join(dir, "media"), Store: st, Log: l.log,
		Gap: time.Millisecond, HourlyCap: 100, transport: s,
		connect: func(context.Context, *instameow.Client) { l.conns <- struct{}{} },
	})
	if err != nil {
		t.Fatal(err)
	}
	l.Backend = b
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case ev := <-b.Events():
				if c, ok := ev.(backend.Checkpoint); ok {
					c.Commit()
				}
				l.mu.Lock()
				l.seen = append(l.seen, ev)
				l.mu.Unlock()
			case <-ctx.Done():
				return
			}
		}
	}()
	t.Cleanup(func() { b.Close(); cancel(); <-done })
	return l, b.Connect(ctx)
}

func seen[T backend.Event](l *live) (out []T) {
	time.Sleep(50 * time.Millisecond)
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, ev := range l.seen {
		if v, ok := ev.(T); ok {
			out = append(out, v)
		}
	}
	return out
}

func login(t *testing.T, dir, user string) {
	src := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(src, []byte(`{"sessionid":"SECRETVALUE","csrftoken":"b","ds_user_id":"`+user+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Import(src, dir); err != nil {
		t.Fatal(err)
	}
}

func testStore(t *testing.T) *store.Store {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestStartRequests(t *testing.T) {
	dir, st, s := t.TempDir(), testStore(t), &site{}
	login(t, dir, "55")
	l, err := startLive(t, dir, st, s)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.take(); len(got) != 2 || !strings.HasPrefix(got[0], "GET /direct/") || !strings.HasPrefix(got[1], "POST ") {
		t.Errorf("first start sent %v", got)
	}
	<-l.conns
	chats, self := seen[backend.ChatList](l), seen[backend.Self](l)
	if len(chats) != 1 || len(chats[0].Chats) != 1 || chats[0].Chats[0].ID != "t1" {
		t.Errorf("chats: %+v", chats)
	}
	if len(self) == 0 || self[len(self)-1].User != (model.User{ID: 999, IGID: "55", Name: "Test Person", Username: "tester"}) {
		t.Errorf("self: %+v", self)
	}
	c, err := loadCookies(dir)
	if err != nil || c.Get("csrftoken") != "ROTATED" {
		t.Error("the changed cookie wasn't saved", err)
	}
	if strings.Contains(l.log.String(), "SECRET") || strings.Contains(l.log.String(), "ROTATED") {
		t.Error("cookies in the log")
	}
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		if info, _ := f.Info(); info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v", f.Name(), info.Mode())
		}
	}
	l.Close()

	l, err = startLive(t, dir, st, s)
	if got := s.take(); err != nil || len(got) != 0 {
		t.Errorf("restarting sent %v, %v", got, err)
	}
	<-l.conns
	l.Close()

	login(t, dir, "55") // fresh cookies for the same account only need the page
	l, err = startLive(t, dir, st, s)
	if got := s.take(); err != nil || len(got) != 1 {
		t.Errorf("after importing again: %v, %v", got, err)
	}
	<-l.conns
	l.Close()

	if err = st.PutChat(model.Chat{ID: "old"}); err != nil {
		t.Fatal(err)
	}
	login(t, dir, "66")
	l, err = startLive(t, dir, st, s)
	if got := s.take(); err != nil || len(got) != 2 {
		t.Errorf("another account: %v, %v", got, err)
	}
	if old, _ := st.Chats(); len(old) != 0 {
		t.Error("kept the other account's chats")
	}
	if used, _ := l.RequestStats(); used != 5 {
		t.Errorf("counted %d requests, want 5", used)
	}
}

func TestStartTrouble(t *testing.T) {
	for name, test := range map[string]struct {
		page func(*http.Request) (*http.Response, error)
		want string
	}{
		"logged out": {func(*http.Request) (*http.Response, error) {
			return response(302, "https://www.instagram.com/accounts/login/?next=/direct/"), nil
		}, "session has ended"},
		"challenge": {func(*http.Request) (*http.Response, error) {
			return response(302, "https://www.instagram.com/challenge/abc/"), nil
		}, "confirm it's you"},
		"rate limit":     {func(*http.Request) (*http.Response, error) { return response(429, ""), nil }, "too many requests"},
		"not recognised": {func(*http.Request) (*http.Response, error) { return response(200, ""), nil }, "didn't recognise"},
	} {
		t.Run(name, func(t *testing.T) {
			dir, s := t.TempDir(), &site{page: test.page}
			login(t, dir, "55")
			l, err := startLive(t, dir, testStore(t), s)
			if !errors.Is(err, backend.ErrStopped) {
				t.Errorf("got %v", err)
			}
			if got := s.take(); len(got) != 1 {
				t.Errorf("sent %v", got)
			}
			var stops []backend.StateChanged
			for _, ev := range seen[backend.StateChanged](l) {
				if ev.State == backend.StateStopped {
					stops = append(stops, ev)
				}
			}
			if len(stops) != 1 || !strings.Contains(stops[0].Detail, test.want) {
				t.Errorf("stops: %+v", stops)
			}
			if len(l.conns) != 0 {
				t.Error("connected anyway")
			}
		})
	}
}
