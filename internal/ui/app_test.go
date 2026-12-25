package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"igloo/internal/backend"
	"igloo/internal/config"
	"igloo/internal/core"
	"igloo/internal/demo"
	"igloo/internal/media"
	"igloo/internal/model"
	"igloo/internal/store"
)

type rig struct {
	t    *testing.T
	a    *App
	be   *demo.Backend
	msgs chan tea.Msg
}

func start(t *testing.T, w, h int) *rig {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	be := demo.New()
	be.Delay, be.Quiet = 0, true
	c, err := core.New(core.Options{Backend: be, Store: st, Receipts: true, Typing: true})
	if err != nil {
		t.Fatal(err)
	}
	lib, err := media.New(t.TempDir(), be.FetchMedia)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Notifications = false
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); time.Sleep(20 * time.Millisecond); st.Close() })
	r := &rig{t: t, be: be, a: New(ctx, Options{Core: c, Media: lib, Config: cfg, Demo: true}), msgs: make(chan tea.Msg, 4096)}
	go c.Run(ctx)
	r.do(r.a.Init())
	r.send(tea.WindowSizeMsg{Width: w, Height: h})
	r.until("the chat list", func() bool { return len(r.a.chats) > 5 && r.a.core.Status().State == backend.StateConnected })
	return r
}

func (r *rig) do(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		switch msg := cmd().(type) {
		case nil:
		case tea.BatchMsg:
			for _, c := range msg {
				r.do(c)
			}
		default:
			r.msgs <- msg
		}
	}()
}

func (r *rig) send(msg tea.Msg) {
	r.t.Helper()
	_, cmd := r.a.Update(msg)
	r.do(cmd)
	r.check()
}

// until handles background results until ok, failing after a few seconds.
func (r *rig) until(what string, ok func() bool) {
	r.t.Helper()
	deadline := time.After(5 * time.Second)
	for !ok() {
		select {
		case m := <-r.msgs:
			r.send(m)
		case <-deadline:
			r.t.Fatalf("timed out waiting for %s\n%s", what, r.screen())
		}
	}
}

func (r *rig) screen() string { return ansi.Strip(r.a.View().Content) }

// check makes sure the screen is exactly filled and pictures stay inside their panes.
func (r *rig) check() {
	r.t.Helper()
	v := r.a.View()
	if r.a.w < 30 || r.a.h < 10 {
		return
	}
	lines := strings.Split(v.Content, "\n")
	if len(lines) != r.a.h {
		r.t.Fatalf("%dx%d: %d lines\n%s", r.a.w, r.a.h, len(lines), r.screen())
	}
	for i, l := range lines {
		// Drawing a dialog trims plain spaces at the end of lines.
		if n := width(l); n > r.a.w || (n < r.a.w && r.a.dialog() == nil && r.a.tags() == nil) {
			r.t.Fatalf("%dx%d: line %d is %d wide\n%s", r.a.w, r.a.h, i, n, r.screen())
		}
	}
	d := r.a.dialog()
	for _, img := range v.Images {
		box := image.Rect(img.X, img.Y, img.X+img.Width, img.Y+img.Height).Intersect(*img.Clip)
		if !box.In(image.Rect(0, 0, r.a.w, r.a.h-1)) {
			r.t.Fatalf("picture outside the screen: %v", box)
		}
		if d != nil && !d.preview && box.Overlaps(image.Rect(d.x, d.y, d.x+d.w, d.y+d.h)) {
			r.t.Fatalf("picture over a dialog: %v", box)
		}
	}
	if c := v.Cursor; c != nil && !image.Pt(c.X, c.Y).In(image.Rect(0, 0, r.a.w, r.a.h)) {
		r.t.Fatalf("cursor outside the screen: %v", c.Position)
	}
}

var special = map[string]tea.Key{
	"enter": {Code: tea.KeyEnter}, "esc": {Code: tea.KeyEscape}, "tab": {Code: tea.KeyTab}, "up": {Code: tea.KeyUp}, "down": {Code: tea.KeyDown},
	"pgup": {Code: tea.KeyPgUp}, "pgdown": {Code: tea.KeyPgDown}, "backspace": {Code: tea.KeyBackspace}, "space": {Code: tea.KeySpace, Text: " "},
}

func (r *rig) keys(names ...string) {
	r.t.Helper()
	for _, name := range names {
		k, ok := special[name]
		if c, isCtrl := strings.CutPrefix(name, "ctrl+"); isCtrl {
			k = tea.Key{Code: rune(c[0]), Mod: tea.ModCtrl}
		} else if !ok {
			k = tea.Key{Code: []rune(name)[0], Text: name}
		}
		r.send(tea.KeyPressMsg(k))
	}
}

func (r *rig) typeText(s string) {
	r.t.Helper()
	for _, c := range s {
		r.send(tea.KeyPressMsg(tea.Key{Code: c, Text: string(c)}))
	}
}

func (r *rig) open(id string) {
	r.t.Helper()
	r.do(r.a.openChat(id))
	r.until("chat "+id, func() bool { return r.a.chat.Synced && len(r.a.msgs) > 0 })
}

func (r *rig) called(prefix string) bool {
	for _, c := range r.be.Calls() {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func (r *rig) pick(title string) {
	r.t.Helper()
	d := r.a.dialog()
	if d == nil {
		r.t.Fatalf("no dialog to pick %q from", title)
	}
	for i, it := range d.items {
		if strings.Contains(it.title, title) {
			d.sel = i
			r.keys("enter")
			return
		}
	}
	r.t.Fatalf("no %q in %q", title, d.title)
}

func (r *rig) last() model.Message { return r.a.msgs[len(r.a.msgs)-1] }

func (r *rig) selectText(prefix string) {
	r.t.Helper()
	for _, m := range r.a.msgs {
		if strings.HasPrefix(m.Text, prefix) {
			r.a.setFocus(onMessages)
			r.a.selected = m.ID
			r.a.refresh()
			return
		}
	}
	r.t.Fatalf("no message %q", prefix)
}

func TestHeart(t *testing.T) {
	r := start(t, 120, 40)
	r.open("202")
	r.selectText("Booked")
	if s := r.a.drawStatus(); !strings.Contains(s, "H heart") {
		t.Errorf("no hint in %q", s)
	}
	mine := func() string {
		for _, re := range r.a.message(r.a.selected).Reactions {
			if re.UserID == r.a.core.Self().ID {
				return re.Emoji
			}
		}
		return ""
	}
	r.keys("H")
	r.until("the heart", func() bool { return mine() == "❤" })
	r.keys("H")
	r.until("no heart", func() bool { return mine() == "" })
}

func TestAlerts(t *testing.T) {
	// A stand-in for notify-send that writes down what it's told to show.
	dir := t.TempDir()
	shown := filepath.Join(dir, "shown")
	script := "#!/bin/sh\nprintf '%s|' \"$@\" > '" + shown + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "notify-send"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	r := start(t, 120, 40)
	r.open("202")
	var run func(tea.Cmd) int
	run = func(cmd tea.Cmd) (bells int) {
		if cmd == nil {
			return 0
		}
		switch msg := cmd().(type) {
		case tea.BatchMsg:
			for _, c := range msg {
				bells += run(c)
			}
		case tea.RawMsg:
			if msg.Msg == "\a" {
				bells++
			}
		}
		return bells
	}
	alert := func(chat string) (int, string) {
		_ = os.Remove(shown)
		bells := run(r.a.coreChanged(core.Update{ChatID: chat, Incoming: &model.Message{ChatID: chat, SenderID: 2, SenderName: "Maya", Text: "SECRET"}}))
		text, _ := os.ReadFile(shown)
		return bells, string(text)
	}
	if bells, text := alert("101"); bells != 0 || text != "" {
		t.Errorf("all off: %d bells, %q", bells, text)
	}
	toggle := func(title string) {
		d := settingsDialog(r.a)
		for _, it := range d.items {
			if it.title == title {
				it.do(r.a)
				r.a.closeDialog()
				return
			}
		}
		t.Fatalf("no setting %q", title)
	}
	toggle("Terminal bell")
	if bells, text := alert("101"); bells != 1 || text != "" {
		t.Errorf("only the bell: %d bells, %q", bells, text)
	}
	toggle("Terminal bell")
	toggle("Desktop notifications")
	if bells, text := alert("101"); bells != 0 || !strings.Contains(text, "Maya") || !strings.Contains(text, "SECRET") {
		t.Errorf("only notifications: %d bells, %q", bells, text)
	}
	toggle("Terminal bell")
	toggle("Hide notification contents")
	if bells, text := alert("101"); bells != 1 || !strings.HasSuffix(text, "|--|New Instagram message|Open igloo to read it|") || strings.Contains(text, "Maya") || strings.Contains(text, "SECRET") {
		t.Errorf("hidden contents: %d bells, %q", bells, text)
	}
	if bells, text := alert("202"); bells != 0 || text != "" {
		t.Errorf("alerted for the chat on the screen: %d bells, %q", bells, text)
	}
}

func TestSettingsAreSaved(t *testing.T) {
	r := start(t, 120, 40)
	r.open("101")
	r.keys("esc", ",")
	if !strings.Contains(r.screen(), "until you quit") {
		t.Error("the demo doesn't say its settings are temporary")
	}
	r.keys("enter", "enter", "esc") // nowhere to save, but no trouble either

	path := filepath.Join(t.TempDir(), "config.toml")
	r.a.cfgPath = path
	want := config.Default()
	for i, flip := range []*bool{&want.ReadReceipts, &want.Typing, &want.Notifications, &want.HideContents, &want.Bell} {
		r.keys(",")
		for range i {
			r.keys("j")
		}
		r.keys("enter")
		*flip = settingsDialog(r.a).items[i].hint == "on"
		r.keys("esc")
		if got, err := config.Load(path); err != nil || got != want {
			t.Errorf("setting %d: got %+v, %v, want %+v", i, got, err, want)
		}
	}

	if err := os.WriteFile(path, []byte("bell = maybe"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.keys(",", "enter", "esc")
	if !strings.HasPrefix(r.a.toast, "Not saved") {
		t.Errorf("a failure only said %q", r.a.toast)
	}
}

func TestEverySize(t *testing.T) {
	for _, w := range []int{30, 45, 79, 80, 100, 119, 120, 150, 240} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			t.Parallel()
			r := start(t, w, 40)
			for _, h := range []int{10, 14, 24, 29, 30, 60} {
				r.send(tea.WindowSizeMsg{Width: w, Height: h})
				for _, id := range []string{"101", "202", "103", "104", "105", "106"} {
					r.open(id)
					r.keys("esc", "k", "k", "pgup", "G", "I", "I", "?", "esc", "m", "esc", "ctrl+k", "esc", "space", "esc", "/", "esc", "esc", "j", "k", "?", "esc")
				}
			}
			for _, h := range []int{1, 5, 9} {
				r.send(tea.WindowSizeMsg{Width: 12, Height: h})
			}
		})
	}
}

func TestPanes(t *testing.T) {
	for w, want := range map[int][3]bool{60: {false, true, false}, 100: {true, true, false}, 130: {true, true, true}} {
		r := start(t, w, 40)
		r.open("101")
		l := r.a.lay
		if got := [3]bool{l.chats.Dx() > 0, l.convo.Dx() > 0, l.details.Dx() > 0}; got != want {
			t.Errorf("width %d shows %v", w, got)
		}
	}
	r := start(t, 60, 30)
	r.open("101")
	r.keys("esc", "esc")
	if r.a.lay.chats.Dx() == 0 || r.a.lay.convo.Dx() > 0 {
		t.Error("esc doesn't go back to the chats in a narrow window")
	}
}

func TestSendReplyEditUnsend(t *testing.T) {
	r := start(t, 120, 40)
	r.open("101")
	r.typeText("hello q ? m")
	r.keys("ctrl+j")
	r.typeText("two")
	r.keys("enter")
	r.until("the message", func() bool { return r.last().Text == "hello q ? m\ntwo" && r.last().Status == model.StatusSent })
	if r.a.input.Value() != "" {
		t.Error("input not cleared")
	}
	r.keys("ctrl+l")
	if r.a.editing == nil || r.a.input.Value() != "hello q ? m\ntwo" {
		t.Fatal("not editing")
	}
	r.typeText("!")
	r.keys("enter")
	r.until("the edit", func() bool { return r.last().Text == "hello q ? m\ntwo!" && r.last().Edits == 1 })

	r.selectText("Thursday evening")
	r.keys("r")
	r.typeText("yes")
	if !strings.Contains(r.screen(), "↩ Maya Lind") {
		t.Error("no reply bar")
	}
	r.keys("enter")
	r.until("the reply", func() bool { return r.last().Text == "yes" && r.last().ReplyText == "Thursday evening! Dinner?" })

	r.keys("esc", "d")
	r.pick("Cancel")
	if r.called("unsend") {
		t.Fatal("cancel unsent it")
	}
	r.keys("d")
	r.pick("Unsend")
	r.until("unsending", func() bool { return r.last().Text != "yes" })
	r.selectText("Thursday evening")
	r.keys("d")
	if r.a.dialog() != nil {
		t.Error("offered to unsend someone else's message")
	}
	r.keys("e")
	if r.a.editing != nil {
		t.Error("offered to edit someone else's message")
	}
}

func TestReactAndDrafts(t *testing.T) {
	r := start(t, 120, 40)
	r.open("101")
	r.typeText("half a thought")
	r.open("202")
	if r.a.input.Value() != "" {
		t.Error("draft leaked into another chat")
	}
	r.selectText("Booked")
	r.keys("a")
	r.typeText("fire")
	if it := r.a.dialog().current(); it == nil || !strings.HasPrefix(it.title, "🔥") {
		t.Fatalf("searching for fire found %v", it)
	}
	r.keys("enter")
	r.until("the reaction", func() bool { m := r.a.message(r.a.selected); return m != nil && len(m.Reactions) == 1 })
	r.keys("i")
	r.typeText("@no")
	r.keys("tab")
	if got := r.a.input.Value(); got != "@noor.films " {
		t.Errorf("completed to %q", got)
	}
	r.open("101")
	if got := r.a.input.Value(); got != "half a thought" {
		t.Errorf("draft is %q", got)
	}
}

func TestReadReceiptOnlyWhenVisible(t *testing.T) {
	r := start(t, 120, 40)
	r.send(tea.BlurMsg{})
	r.open("103")
	time.Sleep(1700 * time.Millisecond)
	for len(r.msgs) > 0 {
		r.send(<-r.msgs)
	}
	if r.called("read") {
		t.Fatal("marked read while the window wasn't focused")
	}
	r.send(tea.FocusMsg{})
	r.until("the receipt", func() bool { return r.called("read 103") })
}

func TestOlderMessagesKeepPlace(t *testing.T) {
	r := start(t, 100, 30)
	r.open("101")
	n := len(r.a.msgs)
	r.keys("esc")
	for r.a.view.top() > 3 {
		r.keys("k")
	}
	r.a.view.scroll(-1)
	see := func() string { // the message on the bottom row
		return r.a.view.blocks[r.a.view.at(r.a.view.h-1)].id
	}
	r.a.view.scroll(1 << 20)
	before := see()
	r.do(r.a.scroll(1))
	r.until("older messages", func() bool { return len(r.a.msgs) > n })
	if after := see(); after != before {
		t.Errorf("the view jumped from %s to %s", before, after)
	}
	before = see()
	r.be.Emit(backend.MessageAdded{Message: model.Message{ID: "new", ChatID: "101", SenderID: 2, Text: "new", Time: time.Now()}})
	r.until("the new message", func() bool { return r.last().ID == "new" })
	if see() != before {
		t.Error("a new message moved the view while reading older ones")
	}
}

func TestMouse(t *testing.T) {
	r := start(t, 130, 40)
	click := func(x, y int) {
		r.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		r.send(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	}
	click(5, 2+r.a.lay.chatH) // second chat
	r.until("the chat", func() bool { return r.a.current == "202" && r.a.chat.Synced })
	r.open("101")
	l := r.a.lay.convo
	x := l.Max.X - 1
	r.send(tea.MouseClickMsg{X: x, Y: l.Max.Y - 1, Button: tea.MouseLeft})
	r.send(tea.MouseMotionMsg{X: x, Y: l.Min.Y, Button: tea.MouseLeft})
	if r.a.view.top() != 0 {
		t.Errorf("dragging to the top gave row %d", r.a.view.top())
	}
	r.send(tea.MouseMotionMsg{X: 3, Y: 500, Button: tea.MouseLeft})
	if r.a.view.fromBottom != 0 {
		t.Error("dragging to the bottom didn't get there")
	}
	r.send(tea.MouseReleaseMsg{X: x, Y: l.Max.Y})
	r.send(tea.MouseMotionMsg{X: x, Y: l.Min.Y})
	if r.a.view.fromBottom != 0 {
		t.Error("still dragging after release")
	}
	r.send(tea.MouseWheelMsg{X: l.Min.X + 5, Y: l.Min.Y + 5, Button: tea.MouseWheelUp})
	if r.a.view.fromBottom != 3 {
		t.Error("wheel didn't scroll")
	}
	click(l.Min.X+5, l.Max.Y-2)
	if r.a.focus != onMessages || r.a.selected == "" {
		t.Error("click didn't select a message")
	}
}

func TestChatActions(t *testing.T) {
	r := start(t, 120, 40)
	r.open("202")
	r.keys("esc", "m")
	r.pick("Mute")
	r.until("mute", func() bool { return r.a.chat.Muted })
	r.keys("m")
	r.pick("Rename")
	r.keys("ctrl+u")
	r.a.dialog().input.SetValue("Porto")
	r.keys("enter")
	r.until("rename", func() bool { return r.a.chat.Title == "Porto" })
	r.keys("m")
	r.pick("Remove someone")
	r.pick("Jun")
	r.pick("Remove")
	r.until("removal", func() bool { return len(r.a.chat.Members) == 2 })
	r.keys("m")
	r.pick("Add someone")
	r.typeText("sam")
	r.keys("enter")
	r.until("search results", func() bool { return len(r.a.dialog().items) == 1 })
	r.keys("enter")
	r.until("adding", func() bool { return len(r.a.chat.Members) == 3 })
	r.keys("m")
	r.pick("Leave")
	if r.called("leave") {
		t.Fatal("left without asking")
	}
	r.pick("Leave")
	r.until("leaving", func() bool { return r.a.current == "" })
}

func TestNewChatAndGroup(t *testing.T) {
	r := start(t, 120, 40)
	r.keys("n")
	r.typeText("sam")
	if r.called("search") {
		t.Fatal("searched while typing")
	}
	r.keys("enter")
	r.until("results", func() bool { return len(r.a.dialog().items) == 1 })
	r.keys("enter")
	r.until("the draft", func() bool { return r.a.chat.Draft })
	r.typeText("hi")
	r.keys("enter")
	r.until("the new chat", func() bool { return r.a.current != "" && !r.a.chat.Draft && len(r.a.msgs) == 1 && r.a.chat.Synced })

	r.keys("ctrl+n")
	r.typeText("a")
	r.keys("enter")
	r.until("results", func() bool { return len(r.a.dialog().items) > 3 })
	r.keys("tab", "ctrl+g")
	if r.a.dialog() == nil || r.called("group") {
		t.Fatal("made a group with one person")
	}
	r.keys("down", "tab", "enter")
	if r.a.dialog() == nil || r.called("group") {
		t.Fatal("enter did more than search")
	}
	if !strings.Contains(r.screen(), "ctrl+g create a group with 2") {
		t.Fatalf("no hint\n%s", r.screen())
	}
	r.typeText("zzz") // searching again keeps who's marked
	r.keys("enter")
	r.until("no results", func() bool { return strings.Contains(r.screen(), "Nobody found") })
	r.keys("ctrl+g")
	r.until("the group", func() bool { return r.a.chat.Group && len(r.a.chat.Members) == 2 })
}

func TestRequests(t *testing.T) {
	r := start(t, 120, 40)
	r.keys("]")
	if len(r.a.chats) != 1 {
		t.Fatal("no requests listed")
	}
	r.keys("enter")
	r.until("the request", func() bool { return len(r.a.msgs) == 1 })
	r.typeText("hello")
	r.keys("enter")
	if r.called("send") || r.a.input.Value() != "" {
		t.Error("wrote to a request before accepting it")
	}
	r.keys("ctrl+a")
	r.until("accepting", func() bool { return !r.a.chat.IsRequest() && !r.a.requests })
}

func TestStickersAndFiles(t *testing.T) {
	r := start(t, 120, 40)
	r.open("101")
	r.keys("ctrl+s")
	r.until("the tray", func() bool { return r.a.dialog() != nil })
	r.until("the preview", func() bool {
		p := r.a.pics[r.a.dialog().current().url]
		return p != nil && p.img != nil
	})
	d := r.a.dialog()
	at := tea.MouseClickMsg{X: d.x + 6, Y: d.listY + 4, Button: tea.MouseLeft}
	r.send(at)
	if r.a.dialog() == nil || d.sel != 4 || r.called("sticker 101") {
		t.Fatal("the first click should only select")
	}
	r.send(at)
	r.until("the sticker", func() bool {
		m := r.last()
		return m.Status == "" && len(m.Attachments) == 1 && m.Attachments[0].Kind == model.KindSticker
	})

	path := filepath.Join(t.TempDir(), "my photo.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = png.Encode(f, image.NewRGBA(image.Rect(0, 0, 40, 30))); err != nil {
		t.Fatal(err)
	}
	f.Close()
	r.keys("ctrl+t")
	r.a.dialog().input.SetValue("'" + path + "'")
	r.keys("enter")
	r.until("the photo", func() bool {
		m := r.last()
		return m.Status == "" && len(m.Attachments) == 1 && m.Attachments[0].Kind == model.KindImage
	})
}

func TestSearchJumps(t *testing.T) {
	r := start(t, 120, 40)
	r.open("202")
	r.open("101")
	r.keys("esc", "/")
	r.typeText("terrace")
	if n := len(r.a.dialog().items); n != 2 {
		t.Fatalf("%d results", n)
	}
	r.keys("down", "enter")
	r.until("the jump", func() bool { return r.a.current == "202" && r.a.focus == onMessages })
	if m := r.a.message(r.a.selected); m == nil || !strings.Contains(strings.ToLower(m.Text), "terrace") {
		t.Errorf("selected %v", m)
	}
}

func TestFailureAndStop(t *testing.T) {
	r := start(t, 120, 40)
	r.open("101")
	r.be.Fail(errors.New("no network"))
	r.typeText("will fail")
	r.keys("enter")
	r.until("the failure", func() bool { return r.last().Status == model.StatusFailed })
	if !strings.Contains(r.screen(), "Not sent: no network") {
		t.Error("failure isn't shown\n" + r.screen())
	}
	r.be.Fail(nil)
	r.keys("esc", "R")
	r.until("the retry", func() bool { return r.last().Text == "will fail" && r.last().Status == "" })
	r.be.Emit(backend.StateChanged{State: backend.StateStopped, Detail: "Instagram wants you to confirm it's you."})
	r.until("the explanation", func() bool { return r.a.dialog() != nil })
	if s := r.screen(); !strings.Contains(s, "confirm it's you") || !strings.Contains(s, "Stopped") {
		t.Error(s)
	}
}

func TestHostileText(t *testing.T) {
	r := start(t, 100, 30)
	nasty := "\x1b[2J\x1b]52;c;aGk=\x07\u202e" + strings.Repeat("👨‍👩‍👧", 80) + strings.Repeat("z", 300) + "\n\n\t`*_~"
	r.be.Emit(backend.ChatUpdated{Chat: model.Chat{ID: "x", Title: nasty, Group: true, Members: []model.User{{ID: 5, Name: nasty, Username: nasty}}, Activity: time.Now(), Synced: true}})
	for i, a := range []model.Attachment{{Kind: model.KindFile, Name: nasty}, {Kind: model.KindShare, Title: nasty, Subtitle: nasty, Link: nasty},
		{Kind: model.KindImage, Width: 100000, Height: 1, URL: "demo:///none"}, {Kind: model.KindImage, Width: 1, Height: 100000, URL: "demo:///none"}, {}} {
		r.be.Emit(backend.MessageAdded{Message: model.Message{ID: fmt.Sprint(i), ChatID: "x", SenderID: 5, SenderName: nasty, Text: nasty, ReplyID: "0", ReplyName: nasty, ReplyText: nasty,
			Attachments: []model.Attachment{a}, Reactions: []model.Reaction{{UserID: 5, Emoji: nasty}}, Time: time.Now()}})
	}
	r.until("the chat", func() bool { return r.a.index("x") >= 0 })
	r.open("x")
	r.until("the messages", func() bool { return len(r.a.msgs) == 5 })
	r.keys("esc", "k", "k", "k", "space", "esc", "m", "esc")
	for _, w := range []int{31, 60, 80, 121} {
		r.send(tea.WindowSizeMsg{Width: w, Height: 25})
	}
	if s := r.a.View().Content; strings.Contains(s, "\x1b[2J") || strings.Contains(s, "\x1b]52") || strings.Contains(s, "\u202e") {
		t.Error("escape codes from a message reached the terminal")
	}
}

func TestOpeningMarksRead(t *testing.T) {
	r := start(t, 120, 40)
	r.send(tea.BlurMsg{}) // a terminal that never says it has focus again
	r.a.chatSel = "103"
	from := time.Now()
	r.keys("enter")
	r.until("the receipt", func() bool { return r.called("read 103") && !r.a.chat.Unread })
	if d := time.Since(from); d > time.Second {
		t.Errorf("took %s", d)
	}
	if r.a.focus != onInput {
		t.Error("had to select something")
	}
	// Seen, then straight on to another chat.
	r.be.Emit(backend.MessageAdded{Message: model.Message{ID: "n", ChatID: "103", SenderID: 5, Text: "new", Time: time.Now()}})
	r.until("the message", func() bool { return r.last().ID == "n" })
	r.open("202")
	r.until("the second receipt", func() bool { return r.called("read 103 n") })
}

func TestVoiceClick(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "mpv.conf"), []byte("ao=null\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MPV_HOME", home) // no sound during tests
	r := start(t, 120, 40)
	t.Cleanup(r.a.Close)
	r.open("103")
	line := func() string {
		for _, l := range strings.Split(r.screen(), "\n") {
			if strings.ContainsAny(l, "▁▂▃▄▅▆▇█") && strings.Contains(l, "0:05") {
				return l
			}
		}
		return ""
	}
	click := func() {
		for i, b := range r.a.view.blocks {
			for _, v := range b.voice {
				y := r.a.lay.convo.Min.Y + r.a.view.starts[i] - r.a.view.top() + max(0, r.a.view.h-r.a.view.total) + v.row
				r.send(tea.MouseClickMsg{X: r.a.lay.convo.Min.X + v.x + 3, Y: y, Button: tea.MouseLeft})
				return
			}
		}
		t.Fatal("no voice message\n" + r.screen())
	}
	if !strings.Contains(line(), "▶") {
		t.Fatal(r.screen())
	}
	click()
	r.until("one click to play it", func() bool { return strings.Contains(line(), "❚❚") && !strings.Contains(line(), "▶") })
	seen := map[string]bool{}
	r.until("the bars to move", func() bool { seen[r.bars()] = true; return len(seen) > 5 && len(r.a.levels) == 1 })
	click()
	if !strings.Contains(line(), "▶") {
		t.Error("the second click didn't pause")
	}
	time.Sleep(200 * time.Millisecond)
	before := r.a.player.Position()
	time.Sleep(300 * time.Millisecond)
	if after := r.a.player.Position(); after > before+60*time.Millisecond { // mpv settles slightly
		t.Errorf("still moving while paused: %s to %s", before, after)
	}
	click()
	r.until("it to go on", func() bool { return r.a.player.Position() > before+200*time.Millisecond })
	r.until("the end", func() bool { return r.a.player == nil && strings.Contains(line(), "▶") })
}

func (r *rig) bars() string {
	return strings.Map(func(c rune) rune {
		if strings.ContainsRune(string(barRunes), c) {
			return c
		}
		return -1
	}, r.screen())
}

func TestSkippedReceiptNotice(t *testing.T) {
	r := start(t, 120, 40)
	for range 125 {
		_ = r.be.SetTyping(context.Background(), model.Chat{}, true)
	}
	r.open("103")
	r.until("the notice", func() bool { return strings.Contains(r.screen(), "Read receipt not sent") })
	if !strings.Contains(r.screen(), "receipts paused") {
		t.Error("the status bar doesn't say so\n" + r.screen())
	}
}

func TestQuitAsks(t *testing.T) {
	quits := func(r *rig, key string) bool {
		k := tea.Key{Code: tea.KeyEnter}
		if key == "ctrl+c" {
			k = tea.Key{Code: 'c', Mod: tea.ModCtrl}
		}
		_, cmd := r.a.Update(tea.KeyPressMsg(k))
		found := false
		var walk func(tea.Cmd)
		walk = func(c tea.Cmd) {
			if c == nil {
				return
			}
			switch m := c().(type) {
			case tea.QuitMsg:
				found = true
			case tea.BatchMsg:
				for _, c := range m {
					walk(c)
				}
			}
		}
		walk(cmd)
		return found
	}
	r := start(t, 120, 40)
	r.open("101")
	r.typeText("draft")
	r.keys("ctrl+c")
	if d := r.a.dialog(); d == nil || !d.quit || !strings.Contains(r.screen(), "unsent message") {
		t.Fatal("no prompt\n" + r.screen())
	}
	r.keys("esc")
	if r.a.dialog() != nil || r.a.input.Value() != "draft" {
		t.Error("staying lost something")
	}
	r.keys("esc", "q")
	r.pick("Cancel")
	r.keys("q")
	if !quits(r, "enter") {
		t.Error("enter doesn't quit")
	}
	r.keys("q")
	if !quits(r, "ctrl+c") {
		t.Error("a second ctrl+c doesn't quit")
	}
}

func TestEmojiInMessage(t *testing.T) {
	r := start(t, 130, 40)
	r.open("101")
	insert := func(words string) {
		r.keys("ctrl+e")
		r.typeText(words)
		r.keys("enter")
	}
	r.typeText("ab")
	r.send(tea.KeyPressMsg(tea.Key{Code: tea.KeyLeft}))
	insert("red heart")
	insert("heart on fire")
	if got := r.a.input.Value(); got != "a❤❤\u200d🔥b" || r.a.focus != onInput {
		t.Fatalf("input is %q", got)
	}
	r.keys("ctrl+e", "esc", "enter")
	r.until("the message", func() bool { return r.last().Text == "a❤\ufe0f❤\ufe0f\u200d🔥b" && r.last().Status == "" })
}
