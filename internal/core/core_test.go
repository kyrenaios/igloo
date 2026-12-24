package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"igloo/internal/backend"
	"igloo/internal/demo"
	"igloo/internal/model"
	"igloo/internal/store"
)

func setup(t *testing.T) (*Core, *demo.Backend, *store.Store) {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	be := demo.New()
	be.Delay, be.Quiet = 0, true
	return begin(t, be, st), be, st
}

func begin(t *testing.T, be *demo.Backend, st *store.Store) *Core {
	t.Helper()
	c, err := New(Options{Backend: be, Store: st, Receipts: true, Typing: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = be.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	drain(c, be)
	return c
}

func drain(c *Core, be *demo.Backend) {
	for {
		select {
		case ev := <-be.Events():
			c.apply(ev)
		default:
			return
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func count(be *demo.Backend, prefix string) (n int) {
	for _, call := range be.Calls() {
		if strings.HasPrefix(call, prefix) {
			n++
		}
	}
	return
}

func sorted(t *testing.T, msgs []model.Message) {
	t.Helper()
	seen := map[string]bool{}
	for i, m := range msgs {
		if seen[m.ID] {
			t.Errorf("duplicate %s", m.ID)
		}
		seen[m.ID] = true
		if i > 0 && m.Time.Before(msgs[i-1].Time) {
			t.Errorf("out of order at %d", i)
		}
	}
}

func TestOpenAsksServerOnlyOnce(t *testing.T) {
	c, be, st := setup(t)
	ctx := t.Context()
	must(t, c.Open(ctx, "101"))
	must(t, c.Open(ctx, "101"))
	if n := count(be, "open"); n != 1 {
		t.Errorf("%d requests", n)
	}
	for range 10 {
		must(t, c.Older(ctx, "101"))
	}
	msgs := c.Messages("101")
	sorted(t, msgs)
	if chat, _ := c.Chat("101"); chat.More || len(msgs) != 127 {
		t.Errorf("%d messages, more=%v", len(msgs), chat.More)
	}
	calls := len(be.Calls())
	must(t, c.Older(ctx, "101"))
	// A restart that resumes doesn't need the server either.
	c2, err := New(Options{Backend: be, Store: st})
	must(t, err)
	must(t, c2.Open(ctx, "101"))
	if len(c2.Messages("101")) != 127 || len(be.Calls()) != calls {
		t.Error("restart lost history or made requests")
	}
}

func TestReconnectGap(t *testing.T) {
	c, be, _ := setup(t)
	ctx := t.Context()
	must(t, c.Open(ctx, "101"))
	must(t, c.Older(ctx, "101"))
	before := len(c.Messages("101"))
	chat, _ := c.Chat("101")

	// A few missed messages: the stored history stays.
	for i := range 3 {
		_, err := be.SendText(ctx, chat, backend.Outgoing{Text: fmt.Sprint("missed ", i)})
		must(t, err)
	}
	must(t, be.Connect(ctx))
	drain(c, be)
	must(t, c.Open(ctx, "101"))
	if got := len(c.Messages("101")); got != before+3 {
		t.Errorf("got %d messages, want %d", got, before+3)
	}
	// More than a page missed: keeping the old part would hide a gap.
	for i := range 30 {
		_, err := be.SendText(ctx, chat, backend.Outgoing{Text: fmt.Sprint("later ", i)})
		must(t, err)
	}
	must(t, be.Connect(ctx))
	drain(c, be)
	must(t, c.Open(ctx, "101"))
	if got := len(c.Messages("101")); got != 20 {
		t.Errorf("got %d messages, want one page", got)
	}
	for range 10 {
		must(t, c.Older(ctx, "101"))
	}
	msgs := c.Messages("101")
	sorted(t, msgs)
	if len(msgs) != 127+33 {
		t.Errorf("got %d messages in the end", len(msgs))
	}
}

func TestSendAndEchoInEitherOrder(t *testing.T) {
	c, be, _ := setup(t)
	ctx := t.Context()
	must(t, c.Open(ctx, "101"))
	n := len(c.Messages("101"))
	_, err := c.SendText(ctx, "101", "hello", "")
	must(t, err)
	msgs := c.Messages("101")
	last := msgs[len(msgs)-1]
	if len(msgs) != n+1 || last.Status != model.StatusSent || strings.HasPrefix(last.ID, "local:") {
		t.Fatalf("after sending: %d, %+v", len(msgs), last)
	}
	c.apply(backend.MessageAdded{Message: last}) // the echo after the response
	p := c.pending("101", "", model.Message{Text: "second"})
	echo := p
	echo.ID, echo.Status = "mid.x", ""
	c.apply(backend.MessageAdded{Message: echo}) // the echo before the response
	must(t, c.finish(p, backend.Sent{ID: "mid.x", Time: p.Time}, nil))
	msgs = c.Messages("101")
	sorted(t, msgs)
	if len(msgs) != n+2 {
		t.Errorf("%d messages, want %d", len(msgs), n+2)
	}
	_ = be
}

func TestFailedSendCanBeRetried(t *testing.T) {
	c, be, _ := setup(t)
	ctx := t.Context()
	must(t, c.Open(ctx, "101"))
	n := len(c.Messages("101"))
	be.Fail(errors.New("offline"))
	if _, err := c.SendText(ctx, "101", "hello", ""); err == nil {
		t.Fatal("no error")
	}
	msgs := c.Messages("101")
	failed := msgs[len(msgs)-1]
	if failed.Status != model.StatusFailed || failed.Error != "offline" || failed.Text != "hello" {
		t.Fatalf("%+v", failed)
	}
	be.Fail(nil)
	must(t, c.Retry(ctx, failed))
	msgs = c.Messages("101")
	if last := msgs[len(msgs)-1]; len(msgs) != n+1 || last.Status != model.StatusSent || last.OTID != failed.OTID {
		t.Fatalf("%d messages, %+v", len(msgs), last)
	}
	if _, err := c.SendText(ctx, "101", strings.Repeat("é", 1001), ""); err == nil || len(c.Messages("101")) != n+1 {
		t.Error("sent a message that's too long")
	}
	if _, err := c.SendText(ctx, "101", strings.Repeat("é", 1000), ""); err != nil {
		t.Error(err)
	}
}

func TestReadReceipts(t *testing.T) {
	c, be, _ := setup(t)
	ctx := t.Context()
	must(t, c.Open(ctx, "101"))
	must(t, c.MarkRead(ctx, "101"))
	must(t, c.MarkRead(ctx, "101"))
	if n := count(be, "read"); n != 1 {
		t.Errorf("%d receipts", n)
	}
	c.SetReceipts(false)
	must(t, c.Open(ctx, "103"))
	must(t, c.MarkRead(ctx, "103"))
	c.SetReceipts(true)
	must(t, c.Open(ctx, "106"))
	must(t, c.MarkRead(ctx, "106")) // a message request
	if n := count(be, "read"); n != 1 {
		t.Errorf("%d receipts, want none with the setting off or for requests", n)
	}
	if chat, _ := c.Chat("103"); chat.Unread {
		t.Error("still unread here")
	}
}

func TestTypingIsThrottled(t *testing.T) {
	c, be, _ := setup(t)
	for range 50 {
		must(t, c.Type(t.Context(), "101", true))
	}
	must(t, c.Type(t.Context(), "101", false))
	must(t, c.Type(t.Context(), "101", false))
	if n := count(be, "typing"); n != 2 {
		t.Errorf("%d typing requests, want one start and one stop", n)
	}
	c.SetTypingEnabled(false)
	must(t, c.Type(t.Context(), "101", true))
	if n := count(be, "typing"); n != 2 {
		t.Error("typing sent while off")
	}
}

func TestIncoming(t *testing.T) {
	c, _, _ := setup(t)
	add := func(chat, id string, from int64) *Update {
		return c.apply(backend.MessageAdded{Message: model.Message{ID: id, ChatID: chat, SenderID: from, Text: "x", Time: time.Now()}})
	}
	if add("101", "a", 2).Incoming == nil {
		t.Error("no notification")
	}
	if add("101", "a", 2).Incoming != nil {
		t.Error("notified twice")
	}
	if add("101", "b", demo.SelfID).Incoming != nil {
		t.Error("notified about my own message from another device")
	}
	if add("104", "c", 6).Incoming != nil {
		t.Error("notified for a muted chat")
	}
	if c.Chats(false)[0].ID != "101" || c.Chats(false)[1].ID != "104" {
		t.Error("chats aren't sorted")
	}
}

func TestReactions(t *testing.T) {
	c, be, _ := setup(t)
	ctx := t.Context()
	must(t, c.Open(ctx, "202"))
	find := func() model.Message {
		msgs := c.Messages("202")
		return msgs[slices.IndexFunc(msgs, func(m model.Message) bool { return strings.HasPrefix(m.Text, "Terrace") })]
	}
	must(t, c.React(ctx, find(), "🔥"))
	if r := find().Reactions; len(r) != 3 || r[2].Emoji != "🔥" {
		t.Errorf("replace: %+v", r)
	}
	must(t, c.React(ctx, find(), "🔥"))
	if r := find().Reactions; len(r) != 2 {
		t.Errorf("toggle: %+v", r)
	}
	be.Fail(errors.New("no"))
	if c.React(ctx, find(), "🔥") == nil || len(find().Reactions) != 2 {
		t.Error("a failed reaction stayed")
	}
}

func TestDraftBecomesChat(t *testing.T) {
	c, _, _ := setup(t)
	ctx := t.Context()
	people, err := c.SearchPeople(ctx, "sam")
	must(t, err)
	id, err := c.StartChat(ctx, people)
	must(t, err)
	if chat, _ := c.Chat(id); !chat.Draft {
		t.Fatal("not a draft")
	}
	id2, err := c.SendText(ctx, id, "hi Sam", "")
	must(t, err)
	if _, ok := c.Chat(id); ok || id2 == id {
		t.Error("the draft is still there")
	}
	must(t, c.Open(ctx, id2))
	if msgs := c.Messages(id2); len(msgs) != 1 || msgs[0].Text != "hi Sam" {
		t.Errorf("%+v", msgs)
	}
}

func TestStopStaysVisible(t *testing.T) {
	c, _, _ := setup(t)
	c.apply(backend.StateChanged{State: backend.StateStopped, Detail: "challenge"})
	c.apply(backend.StateChanged{State: backend.StateReconnecting})
	if s := c.Status(); s.State != backend.StateStopped || s.Detail != "challenge" {
		t.Errorf("%+v", s)
	}
}

func TestSearchEscapes(t *testing.T) {
	c, _, _ := setup(t)
	must(t, c.Open(context.Background(), "101"))
	if got, err := c.Search("%"); err != nil || len(got) != 0 {
		t.Errorf("%d results, %v", len(got), err)
	}
	if got, _ := c.Search("DINNER"); len(got) != 1 {
		t.Errorf("%d results", len(got))
	}
}

func TestSkippedReceiptIsReported(t *testing.T) {
	c, be, _ := setup(t)
	ctx := t.Context()
	must(t, c.Open(ctx, "101"))
	must(t, c.Open(ctx, "103"))
	for used, _ := be.RequestStats(); used < 120; used++ {
		must(t, be.SetTyping(ctx, model.Chat{}, true))
	}
	if c.ReceiptsPaused() {
		t.Error("paused at 120")
	}
	must(t, be.SetTyping(ctx, model.Chat{}, true))
	if !c.ReceiptsPaused() {
		t.Error("not paused at 121")
	}
	if err := c.MarkRead(ctx, "101"); !errors.Is(err, ErrReceiptSkipped) || count(be, "read") != 0 {
		t.Errorf("got %v", err)
	}
	must(t, c.MarkRead(ctx, "101")) // already read here, so nothing was skipped
	c.SetReceipts(false)
	must(t, c.MarkRead(ctx, "103"))
	if c.ReceiptsPaused() {
		t.Error("paused while turned off")
	}
}
