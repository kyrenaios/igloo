// Package ig talks to Instagram through mautrix-meta's web client.
package ig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/mautrix-meta/pkg/instameow"
	"go.mau.fi/mautrix-meta/pkg/instameow/slidetypes"
	"go.mau.fi/mautrix-meta/pkg/messagix/cookies"
	"go.mau.fi/mautrix-meta/pkg/messagix/dgw"
	"go.mau.fi/util/exhttp"

	"igloo/internal/backend"
	"igloo/internal/model"
	"igloo/internal/store"
)

const (
	keySeq      = "ig.seq"
	keyAccount  = "ig.account"
	keyRequests = "ig.requests"

	connectTimeout = 3 * time.Minute
	requestTimeout = 90 * time.Second

	maxDrops       = 6 // connection drops within dropWindow before giving up
	dropWindow     = 10 * time.Minute
	resnapshotGap  = 30 * time.Minute
	typingFailures = 3
)

type syncPoint struct {
	Seq  int64     `json:"seq"`
	Time time.Time `json:"time"`
}

type Options struct {
	StateDir  string
	MediaDir  string // emptied when the account changes
	Store     *store.Store
	Log       io.Writer
	Typing    bool
	Gap       time.Duration
	HourlyCap int

	transport http.RoundTripper                        // replaces the network in tests
	connect   func(context.Context, *instameow.Client) // replaces the live connection in tests
}

type Backend struct {
	opts    Options
	cookies *cookies.Cookies
	guard   *guard
	sink    *logSink
	log     zerolog.Logger
	events  chan backend.Event
	cdn     *http.Client

	mu             sync.Mutex
	ctx            context.Context
	cli            *instameow.Client
	seq            syncPoint
	self           model.User
	typing         bool
	typingFails    []time.Time
	drops          []time.Time
	lastResnapshot time.Time
	known          map[string]bool // chats the app has, or is fetching
	inboxCursor    string

	restarting    sync.Mutex
	disconnecting sync.Mutex
}

var _ backend.Backend = (*Backend)(nil)

func New(opts Options) (*Backend, error) {
	c, err := loadCookies(opts.StateDir)
	if err != nil {
		return nil, err
	}
	if err = matchAccount(opts, strconv.FormatInt(c.GetUserID(), 10)); err != nil {
		return nil, err
	}
	if opts.connect == nil {
		opts.connect = func(ctx context.Context, cli *instameow.Client) { cli.Connect(ctx) }
	}
	b := &Backend{
		opts: opts, cookies: c, typing: opts.Typing, sink: &logSink{out: opts.Log},
		events: make(chan backend.Event, 256), known: map[string]bool{},
	}
	var sent []time.Time
	if raw, err := opts.Store.Get(keyRequests); err == nil && raw != nil {
		_ = json.Unmarshal(raw, &sent)
	}
	if raw, err := opts.Store.Get(keySeq); err == nil && raw != nil {
		_ = json.Unmarshal(raw, &b.seq)
	}
	b.guard = newGuard(opts.Gap, opts.HourlyCap, sent)
	b.guard.save = func(times []time.Time) {
		if raw, err := json.Marshal(times); err == nil {
			_ = opts.Store.Put(keyRequests, raw)
		}
	}
	b.guard.onTrip = b.onTrip
	b.sink.onTypingFailure = func() { go b.typingFailed() }
	b.updateSecrets()
	b.log = zerolog.New(b.sink).Level(zerolog.DebugLevel).With().Timestamp().Logger()
	return b, nil
}

// matchAccount clears the local history if it belongs to another account.
// The request count stays, because the limit protects this connection too.
func matchAccount(opts Options, id string) error {
	owner, err := opts.Store.Get(keyAccount)
	if err != nil || string(owner) == id {
		return err
	}
	sent, err := opts.Store.Get(keyRequests)
	if err != nil {
		return err
	}
	if err = opts.Store.Reset(); err != nil {
		return err
	}
	if opts.MediaDir != "" {
		if err = os.RemoveAll(opts.MediaDir); err != nil {
			return err
		}
	}
	if err = os.Remove(statePath(opts.StateDir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if sent != nil {
		if err = opts.Store.Put(keyRequests, sent); err != nil {
			return err
		}
	}
	return opts.Store.Put(keyAccount, []byte(id))
}

func (b *Backend) Events() <-chan backend.Event { return b.events }

func (b *Backend) RequestStats() (int, int) { return b.guard.stats() }

func (b *Backend) updateSecrets() {
	var values []string
	for _, v := range b.cookies.GetAll() {
		values = append(values, v)
	}
	b.sink.setSecrets(values)
}

func (b *Backend) emit(ev backend.Event) {
	b.mu.Lock()
	ctx := b.ctx
	b.mu.Unlock()
	if ctx == nil {
		return
	}
	select {
	case b.events <- ev:
	case <-ctx.Done():
	}
}

// onTrip closes every connection. Nothing reconnects until the user restarts the app.
func (b *Backend) onTrip(reason, link string) {
	b.log.Error().Msg("Safety stop: " + reason)
	go func() {
		b.mu.Lock()
		cli := b.cli
		b.mu.Unlock()
		b.emit(backend.StateChanged{State: backend.StateStopped, Detail: reason, URL: link})
		if cli != nil {
			b.disconnect(cli)
		}
	}()
}

func (b *Backend) newClient() *instameow.Client {
	b.mu.Lock()
	defer b.mu.Unlock()
	cli := instameow.NewClient(instameow.ClientParams{
		Cookies:       b.cookies,
		Log:           b.log,
		Settings:      exhttp.SensibleClientSettings,
		SeqID:         b.seq.Seq,
		SeqIDTS:       b.seq.Time,
		DisableTyping: !b.typing,
		EventHandler:  b.handle,
	})
	h := cli.GetHTTP()
	// Settings timeouts end once the transport is replaced, so every call sets its own deadline.
	if b.cdn == nil {
		b.guard.next = h.HTTP.Transport
		if b.opts.transport != nil {
			b.guard.next = b.opts.transport
		}
		b.cdn = &http.Client{Transport: b.guard.next, Timeout: 5 * time.Minute, CheckRedirect: cdnRedirect}
	}
	h.SetTransportOverride(b.guard)
	h.OnCookiesUpdated = func(context.Context) {
		b.updateSecrets()
		if err := saveCookies(b.opts.StateDir, b.cookies); err != nil {
			b.log.Err(err).Msg("Failed to save cookies")
		}
	}
	b.cli = cli
	return cli
}

func (b *Backend) Connect(ctx context.Context) error {
	b.mu.Lock()
	b.ctx = ctx
	b.mu.Unlock()
	chats, err := b.opts.Store.Chats()
	if err != nil {
		return err
	}
	b.mu.Lock()
	for _, c := range chats {
		b.known[c.ID] = true
	}
	b.mu.Unlock()
	b.emit(backend.StateChanged{State: backend.StateConnecting})
	cli := b.newClient()
	state, _ := os.ReadFile(statePath(b.opts.StateDir))
	return b.start(ctx, cli, state)
}

// start resumes with as few requests as possible: none with fresh saved page
// state, one page load with only a sync position, and the inbox otherwise.
func (b *Backend) start(ctx context.Context, cli *instameow.Client, state []byte) error {
	ctx = b.log.WithContext(ctx)
	loadCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	var err error
	switch {
	case cli.HasSeqID() && state != nil && cli.LoadState(state) == nil:
	case cli.HasSeqID():
		_, err = cli.ReloadIndex(loadCtx)
	default:
		err = b.loadInbox(loadCtx, cli)
	}
	if err != nil {
		return b.fail(err)
	}
	b.setSelf(cli)
	go b.opts.connect(ctx, cli)
	return nil
}

func (b *Backend) setSelf(cli *instameow.Client) {
	self := model.User{ID: cli.GetOwnFBID(), IGID: b.cookies.Get(cookies.IGCookieDSUserID)}
	if raw, err := cli.DumpState(); err == nil {
		var dump struct {
			Configs struct {
				BrowserConfigTable struct {
					PolarisViewer struct {
						Data struct {
							FullName string `json:"full_name"`
							Username string `json:"username"`
						} `json:"data"`
					}
				}
			}
		}
		if json.Unmarshal(raw, &dump) == nil {
			v := dump.Configs.BrowserConfigTable.PolarisViewer.Data
			self.Name, self.Username = v.FullName, v.Username
		}
	}
	b.mu.Lock()
	b.self = self
	b.mu.Unlock()
	b.emit(backend.Self{User: self})
}

func (b *Backend) loadInbox(ctx context.Context, cli *instameow.Client) error {
	viewer, mailbox, err := cli.LoadIndex(ctx)
	if err != nil {
		return err
	}
	self := model.User{ID: cli.GetOwnFBID(), IGID: viewer.ID, Name: viewer.GetName(), Username: viewer.GetUsername()}
	if self.ID == 0 {
		return errors.New("Instagram didn't say which account this is")
	}
	b.mu.Lock()
	b.self = self
	b.inboxCursor = mailbox.ThreadsByFolder.PageInfo.EndCursor
	b.mu.Unlock()
	b.emit(backend.Self{User: self})
	chats := b.convertThreads(mailbox.ThreadsByFolder)
	for _, t := range mailbox.PinnedThreadsV2 {
		if t.AsIGDirectThread != nil {
			c := convertChat(t.AsIGDirectThread, self.ID)
			c.Pinned = true
			if !b.markKnown(c.ID) || !containsChat(chats, c.ID) {
				chats = append(chats, c)
			}
		}
	}
	b.emit(backend.ChatList{Chats: chats, More: mailbox.ThreadsByFolder.PageInfo.HasNextPage})
	b.checkpoint(syncPoint{Seq: mailbox.UQSeqID, Time: time.Now()})
	return nil
}

func containsChat(chats []model.Chat, id string) bool {
	for _, c := range chats {
		if c.ID == id {
			return true
		}
	}
	return false
}

func (b *Backend) convertThreads(list slidetypes.Edged[slidetypes.Node[slidetypes.WrappedThreadInfo]]) []model.Chat {
	b.mu.Lock()
	self := b.self.ID
	b.mu.Unlock()
	var chats []model.Chat
	for _, e := range list.Edges {
		if t := e.Node.AsIGDirectThread; t != nil {
			chats = append(chats, convertChat(t, self))
			b.markKnown(t.ID)
		}
	}
	return chats
}

// markKnown returns false if the chat was already known.
func (b *Backend) markKnown(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.known[id] {
		return false
	}
	b.known[id] = true
	return true
}

func (b *Backend) checkpoint(p syncPoint) {
	b.mu.Lock()
	b.seq = p
	b.mu.Unlock()
	b.emit(backend.Checkpoint{Commit: func() {
		if raw, err := json.Marshal(p); err == nil {
			_ = b.opts.Store.Put(keySeq, raw)
		}
	}})
}

// fail explains an error, and triggers the safety stop if the account needs attention.
func (b *Backend) fail(err error) error {
	if err == nil {
		return nil
	}
	b.log.Warn().Err(err).Msg("Request failed")
	if reason, link := accountProblem(err); reason != "" {
		b.guard.trip(reason, link)
		return backend.ErrStopped
	}
	return friendly(err)
}

func (b *Backend) Close() {
	b.restarting.Lock()
	defer b.restarting.Unlock()
	b.mu.Lock()
	cli := b.cli
	b.cli = nil
	b.mu.Unlock()
	if cli != nil {
		b.disconnect(cli)
	}
}

// disconnect takes turns, because the library doesn't allow overlapping calls.
func (b *Backend) disconnect(cli *instameow.Client) {
	b.disconnecting.Lock()
	defer b.disconnecting.Unlock()
	cli.Disconnect()
}

func (b *Backend) client() (*instameow.Client, error) {
	if b.guard.stopped() {
		return nil, backend.ErrStopped
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cli == nil {
		return nil, errors.New("not connected yet")
	}
	return b.cli, nil
}

// EnableTyping reconnects, because the library only opens the typing connection at the start.
func (b *Backend) EnableTyping(on bool) {
	b.mu.Lock()
	changed := b.typing != on
	b.typing = on
	b.mu.Unlock()
	if changed {
		go b.restart()
	}
}

func (b *Backend) restart() {
	b.restarting.Lock()
	defer b.restarting.Unlock()
	b.mu.Lock()
	old, ctx := b.cli, b.ctx
	b.mu.Unlock()
	if old == nil || ctx == nil || ctx.Err() != nil || b.guard.stopped() {
		return
	}
	state, _ := old.DumpState()
	b.disconnect(old)
	if err := b.start(ctx, b.newClient(), state); err != nil {
		b.emit(backend.StateChanged{State: backend.StateStopped, Detail: err.Error()})
	}
}

func (b *Backend) typingFailed() {
	b.mu.Lock()
	b.typingFails = append(recent(b.typingFails, dropWindow), time.Now())
	off := b.typing && len(b.typingFails) >= typingFailures
	b.mu.Unlock()
	if off {
		b.emit(backend.Notice{Text: "Typing notifications kept failing, so they're off until you restart."})
		b.EnableTyping(false)
	}
}

func recent(times []time.Time, window time.Duration) []time.Time {
	for len(times) > 0 && time.Since(times[0]) > window {
		times = times[1:]
	}
	return times
}

// handle receives everything from the library. Returning an error makes it
// drop the connection and replay, so problems with single events are only logged.
func (b *Backend) handle(ctx context.Context, raw slidetypes.ClientEvent) (err error) {
	defer func() {
		if r := recover(); r != nil {
			b.log.Error().Str("panic", fmt.Sprint(r)).Bytes("stack", debug.Stack()).Msg("Failed to handle event")
			err = nil
		}
	}()
	switch ev := raw.(type) {
	case *slidetypes.Connected:
		b.emit(backend.StateChanged{State: backend.StateConnected})
	case *slidetypes.Disconnected:
		return b.disconnected(ctx, ev)
	case *slidetypes.AuthError:
		_ = b.fail(ev.Error)
	case *slidetypes.SeqIDUpdate:
		b.checkpoint(syncPoint{Seq: ev.SeqID, Time: ev.Timestamp})
	case *slidetypes.ReconnectionStateUpdate:
		return writePrivate(statePath(b.opts.StateDir), ev.State)
	case *slidetypes.ResnapshotRequired:
		go b.resnapshot()
	case *slidetypes.Delta:
		b.handleDelta(ev)
	case *slidetypes.TypingNotification:
		b.emit(backend.Typing{LongChatID: ev.ThreadID, UserIGID: fmt.Sprint(ev.SenderID), On: ev.ActivityStatus != 0})
	}
	return nil
}

var errGiveUp = errors.New("not reconnecting")

func (b *Backend) disconnected(ctx context.Context, ev *slidetypes.Disconnected) error {
	var netErr net.Error
	offline := errors.As(ev.Error, &netErr)
	switch {
	case dgw.IsUnauthorized(ev.Error):
		b.guard.trip("Instagram refused the connection. Your session may have ended.", "https://www.instagram.com/")
		return errGiveUp
	case errors.Is(ev.Error, instameow.ErrMainStreamRejected):
		go b.resnapshot()
		return errGiveUp
	case ev.FailureCount > 5 && !offline:
		b.guard.trip("Instagram keeps closing the connection.", "")
		return errGiveUp
	}
	if ev.FailureCount == 0 {
		b.mu.Lock()
		b.drops = append(recent(b.drops, dropWindow), time.Now())
		drops := len(b.drops)
		b.mu.Unlock()
		if drops > maxDrops && !offline {
			b.guard.trip("The connection kept dropping.", "")
			return errGiveUp
		}
	}
	b.emit(backend.StateChanged{State: backend.StateReconnecting})
	// The library reconnects immediately after a drop, which is needlessly eager.
	return sleep(ctx, 3*time.Second+rand.N(5*time.Second))
}

// resnapshot reloads the inbox when the server can't resume from our position.
func (b *Backend) resnapshot() {
	b.mu.Lock()
	tooSoon := time.Since(b.lastResnapshot) < resnapshotGap
	b.lastResnapshot = time.Now()
	b.seq = syncPoint{}
	b.mu.Unlock()
	if tooSoon {
		b.guard.trip("Instagram keeps asking the app to start over.", "")
		return
	}
	b.emit(backend.StateChanged{State: backend.StateReconnecting, Detail: "reloading chats"})
	b.restart()
}
