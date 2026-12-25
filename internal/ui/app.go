// Package ui is the fullscreen terminal interface.
package ui

import (
	"context"
	"fmt"
	"html"
	"image"
	"os/exec"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"

	"igloo/internal/backend"
	"igloo/internal/config"
	"igloo/internal/core"
	"igloo/internal/media"
	"igloo/internal/model"
)

type focus int

const (
	onChats focus = iota
	onMessages
	onInput
)

type picture struct {
	img   image.Image
	round image.Image
}

type App struct {
	cfgPath string // where settings are saved, if anywhere
	ctx     context.Context
	core    *core.Core
	lib     *media.Library
	cfg     config.Config
	th      *theme
	demo    bool

	w, h         int
	cellW, cellH int
	focus        focus
	focused      bool // the terminal window has keyboard focus

	requests bool // showing message requests instead of the inbox
	chats    []model.Chat
	waiting  int // number of message requests
	chatSel  string
	chatTop  int

	current  string
	chat     model.Chat
	msgs     []model.Message
	selected string // message ID
	view     convo
	details  *bool // nil follows the window's width

	input   textarea.Model
	reply   *model.Message
	editing *model.Message
	drafts  map[string]string
	pasted  map[string]*pasted // pictures waiting to be sent, by chat
	tagging bool               // an @name is being typed, so offer who to tag
	tagSel  int
	picked  map[string]string // emoji chosen from the picker, and their full forms

	recorder *media.Recorder
	player   *media.Player
	starting string               // voice message that's loading
	levels   map[string][]float64 // loudness of voice messages that were played

	dialogs []*dialog
	pics    map[string]*picture
	toast   string
	toastID int
	reading string // chat with a read receipt on its way
	opened  bool   // the current chat was just opened and not marked read yet
	stopped bool
	ticking bool
	drag    string
	lay     layout
}

type Options struct {
	Core   *core.Core
	Media  *media.Library
	Config config.Config
	// ConfigPath is the file the settings menu saves to. The demo has none.
	ConfigPath string
	Demo       bool
}

func New(ctx context.Context, o Options) *App {
	a := &App{ctx: ctx, core: o.Core, lib: o.Media, cfg: o.Config, cfgPath: o.ConfigPath, demo: o.Demo, th: newTheme(), focused: true,
		w: 80, h: 24, cellW: 10, cellH: 20, drafts: map[string]string{}, pasted: map[string]*pasted{}, picked: map[string]string{}, pics: map[string]*picture{}, levels: map[string][]float64{}}
	in := textarea.New()
	in.ShowLineNumbers = false
	in.Prompt = ""
	in.Placeholder = "Message…"
	in.CharLimit = model.MaxTextLength
	in.DynamicHeight, in.MinHeight, in.MaxHeight = true, 1, 6
	in.SetVirtualCursor(false)
	in.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("alt+enter", "ctrl+j", "shift+enter"))
	st := in.Styles()
	for _, s := range []*textarea.StyleState{&st.Focused, &st.Blurred} {
		s.Base, s.Text, s.CursorLine = fg(a.th.text), fg(a.th.text), fg(a.th.text)
		s.Placeholder, s.EndOfBuffer = fg(a.th.dim), fg(a.th.dim)
	}
	in.SetStyles(st)
	a.input = in
	a.refresh()
	return a
}

type (
	coreMsg struct{ update core.Update }
	doneMsg struct {
		err  error
		note string
		then func(*App) tea.Cmd
	}
	picMsg struct {
		url string
		img image.Image
		err error
	}
	playMsg struct {
		url    string
		player *media.Player
		err    error
	}
	levelsMsg struct {
		url    string
		levels []float64
	}
	toastMsg int
	readMsg  string
	tickMsg  struct{}
)

func (a *App) Init() tea.Cmd { return tea.Batch(a.listen(), tea.RequestImageSupport) }

func (a *App) listen() tea.Cmd {
	return func() tea.Msg {
		select {
		case u := <-a.core.Updates():
			return coreMsg{u}
		case <-a.ctx.Done():
			return nil
		}
	}
}

// run does work in the background and reports how it went.
func (a *App) run(note string, fn func(context.Context) error, then func(*App) tea.Cmd) tea.Cmd {
	return func() tea.Msg { return doneMsg{fn(a.ctx), note, then} }
}

func (a *App) say(text string) tea.Cmd {
	a.toast = oneLine(text)
	a.toastID++
	id := a.toastID
	return tea.Tick(5*time.Second, func(time.Time) tea.Msg { return toastMsg(id) })
}

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.w, a.h = msg.Width, msg.Height
	case tea.ImageSupportMsg:
		if msg.CellWidth > 0 && msg.CellHeight > 0 {
			a.cellW, a.cellH = msg.CellWidth, msg.CellHeight
		}
	case tea.FocusMsg:
		a.focused = true
	case tea.BlurMsg:
		a.focused = false
	case coreMsg:
		cmd = tea.Batch(a.listen(), a.coreChanged(msg.update))
	case doneMsg:
		if d := a.dialog(); d != nil {
			d.busy = false
		}
		a.refresh()
		if msg.err != nil {
			cmd = a.say(capital(msg.err.Error()))
		} else {
			if msg.note != "" {
				cmd = a.say(msg.note)
			}
			if msg.then != nil {
				cmd = tea.Batch(cmd, msg.then(a))
			}
		}
	case picMsg:
		if p := a.pics[msg.url]; p != nil && msg.err == nil {
			p.img = msg.img
		}
	case pastedMsg:
		cmd = a.pastedPicture(msg)
	case playMsg:
		cmd = a.started(msg)
	case levelsMsg:
		a.levels[msg.url] = msg.levels
	case toastMsg:
		if int(msg) == a.toastID {
			a.toast = ""
		}
	case readMsg:
		a.reading = ""
		if string(msg) == a.current && a.isReading() {
			cmd = a.markRead(a.current)
		}
	case tickMsg:
		a.ticking = false
	case tea.KeyPressMsg:
		a.focused = true // not every terminal reports focus reliably
		cmd = a.key(msg)
	case tea.PasteMsg:
		cmd = a.paste(msg)
	case tea.MouseMsg:
		if _, ok := msg.(tea.MouseClickMsg); ok {
			a.focused = true
		}
		cmd = a.mouse(msg)
	default:
		if d := a.dialog(); d != nil {
			cmd = a.dialogInput(d, msg)
		} else {
			a.input, cmd = a.input.Update(msg)
		}
	}
	a.refresh()
	return a, tea.Batch(cmd, a.upkeep())
}

func capital(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

func (a *App) coreChanged(u core.Update) tea.Cmd {
	var cmds []tea.Cmd
	if u.Notice != "" {
		cmds = append(cmds, a.say(u.Notice))
	}
	if u.Incoming != nil && (!a.focused || u.ChatID != a.current) {
		cmds = append(cmds, a.alert(*u.Incoming))
	}
	if st := a.core.Status(); st.State == backend.StateStopped && !a.stopped {
		a.stopped = true
		cmds = append(cmds, a.open(stoppedDialog(st)))
	}
	return tea.Batch(cmds...)
}

// alert announces a new message in the ways that are turned on.
func (a *App) alert(m model.Message) tea.Cmd {
	chat, ok := a.core.Chat(m.ChatID)
	if !ok || chat.IsRequest() {
		return nil
	}
	var cmds []tea.Cmd
	if a.cfg.Bell {
		cmds = append(cmds, tea.Raw("\a"))
	}
	if a.cfg.Notifications {
		cmds = append(cmds, a.notify(chat, m))
	}
	return tea.Batch(cmds...)
}

// notice is what a notification says.
func (a *App) notice(chat model.Chat, m model.Message) (title, body string) {
	if a.cfg.HideContents {
		return "New Instagram message", "Open igloo to read it"
	}
	title, body = oneLine(chat.DisplayTitle()), plain(m.Summary())
	if chat.Group && m.SenderName != "" {
		body = oneLine(m.SenderName) + ": " + body
	}
	return title, body
}

func (a *App) notify(chat model.Chat, m model.Message) tea.Cmd {
	title, body := a.notice(chat, m)
	return func() tea.Msg {
		_ = exec.CommandContext(a.ctx, "notify-send", "--app-name=igloo", "--icon=mail-unread", "--", title, html.EscapeString(body)).Run()
		return nil
	}
}

// refresh copies the current state and lays out the screen.
func (a *App) refresh() {
	a.chats = a.core.Chats(a.requests)
	a.waiting = len(a.core.Chats(true))
	if a.requests && a.waiting == 0 {
		a.requests = false
		a.chats = a.core.Chats(false)
	}
	if a.index(a.chatSel) < 0 && len(a.chats) > 0 {
		a.chatSel = a.chats[0].ID
	}
	if a.current != "" {
		chat, ok := a.core.Chat(a.current)
		if !ok {
			a.leaveChat()
		} else {
			a.chat, a.msgs = chat, a.core.Messages(a.current)
			if a.selected != "" && a.message(a.selected) == nil {
				a.selected = ""
				if a.focus == onMessages && len(a.msgs) > 0 {
					a.selected = a.msgs[len(a.msgs)-1].ID
				}
			}
		}
	}
	a.arrange()
}

func (a *App) leaveChat() {
	a.current, a.chat, a.msgs, a.selected = "", model.Chat{}, nil, ""
	a.reply, a.editing = nil, nil
	a.tagging = false
	a.view = convo{}
	a.input.Reset()
	a.setFocus(onChats)
}

func (a *App) index(id string) int {
	return slices.IndexFunc(a.chats, func(c model.Chat) bool { return c.ID == id })
}

func (a *App) message(id string) *model.Message {
	for i := range a.msgs {
		if a.msgs[i].ID == id {
			return &a.msgs[i]
		}
	}
	return nil
}

func (a *App) setFocus(f focus) tea.Cmd {
	if a.current == "" {
		f = onChats
	}
	a.focus = f
	if f != onMessages {
		a.selected = ""
	} else if a.selected == "" && len(a.msgs) > 0 {
		a.selected = a.msgs[len(a.msgs)-1].ID
	}
	if f == onInput {
		return a.input.Focus()
	}
	a.input.Blur()
	return nil
}

func (a *App) openChat(id string) tea.Cmd {
	if id == "" {
		return nil
	}
	var seen tea.Cmd
	if a.current != id {
		a.opened = true
		if a.current != "" && a.editing == nil {
			a.drafts[a.current] = a.input.Value()
		}
		stop := a.current
		if stop != "" && a.isReading() { // seen, but its receipt is still waiting
			seen = a.markRead(stop)
		}
		a.leaveChat()
		a.current, a.chatSel = id, id
		a.input.SetValue(a.drafts[id])
		if err := a.core.Preload(id); err != nil {
			return a.say(err.Error())
		}
		a.refresh()
		if stop != "" {
			go func() { _ = a.core.Type(a.ctx, stop, false) }()
		}
	}
	return tea.Batch(seen, a.setFocus(onInput), a.load(id))
}

func (a *App) markRead(id string) tea.Cmd {
	return a.run("", func(ctx context.Context) error { return a.core.MarkRead(ctx, id) }, nil)
}

func (a *App) load(id string) tea.Cmd {
	return a.run("", func(ctx context.Context) error { return a.core.Open(ctx, id) }, nil)
}

func (a *App) isReading() bool {
	return a.chat.Unread && a.focused && a.lay.convo.Dx() > 0 && a.view.fromBottom == 0 && a.chat.Synced && a.dialog() == nil
}

// upkeep starts whatever the new screen needs: pictures, read receipts and timers.
func (a *App) upkeep() tea.Cmd {
	var cmds []tea.Cmd
	needed := a.placed()
	if d := a.dialog(); d != nil && d.preview && d.current() != nil {
		needed = append(needed, pic{url: d.current().url})
	}
	for _, p := range needed {
		if p.url != "" && a.pics[p.url] == nil {
			a.pics[p.url] = &picture{}
			cmds = append(cmds, a.fetchPicture(p.url))
		}
	}
	if len(a.pics) > 300 { // the disk cache still has them
		keep := map[string]*picture{}
		for _, p := range needed {
			keep[p.url] = a.pics[p.url]
		}
		a.pics = keep
	}
	switch {
	case a.current == "" || !a.isReading():
	case a.opened:
		cmds = append(cmds, a.markRead(a.current))
	case a.reading == "":
		// Messages that arrive in a burst share one receipt.
		a.reading = a.current
		id := a.current
		cmds = append(cmds, tea.Tick(1500*time.Millisecond, func(time.Time) tea.Msg { return readMsg(id) }))
	}
	if a.current != "" && a.chat.Synced && a.focused {
		a.opened = false
	}
	if a.player != nil && !a.player.Active() {
		a.player = nil
	}
	moving := a.player != nil && !a.player.Paused()
	animated := a.dialog() != nil && a.dialog().art != nil
	if !a.ticking && (moving || animated || a.recorder != nil || len(a.core.Typing(a.current)) > 0) {
		a.ticking = true
		wait := 500 * time.Millisecond
		if moving {
			wait = 80 * time.Millisecond
		} else if animated {
			wait = artFrame
		}
		cmds = append(cmds, tea.Tick(wait, func(time.Time) tea.Msg { return tickMsg{} }))
	}
	return tea.Batch(cmds...)
}

func (a *App) fetchPicture(url string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
		defer cancel()
		img, err := a.lib.Picture(ctx, url)
		return picMsg{url, img, err}
	}
}

func (a *App) scroll(rows int) tea.Cmd {
	a.view.scroll(rows)
	if rows > 0 && a.view.top() == 0 && a.chat.More && a.chat.Synced && !a.core.Busy(a.current) {
		id := a.current
		return a.run("", func(ctx context.Context) error { return a.core.Older(ctx, id) }, nil)
	}
	return nil
}

func (a *App) moveMessage(by int) tea.Cmd {
	i := slices.IndexFunc(a.msgs, func(m model.Message) bool { return m.ID == a.selected })
	if len(a.msgs) == 0 {
		return a.scroll(-by)
	}
	if i+by < 0 {
		a.selected = a.msgs[0].ID
		a.arrange()
		return a.scroll(a.view.maxScroll())
	}
	i = min(max(0, i+by), len(a.msgs)-1)
	a.selected = a.msgs[i].ID
	a.arrange()
	a.view.show(a.view.index(a.selected))
	return nil
}

func (a *App) moveChat(by int) tea.Cmd {
	if len(a.chats) == 0 {
		return nil
	}
	i := a.index(a.chatSel) + by
	var cmd tea.Cmd
	if i >= len(a.chats) && !a.requests && a.core.MoreChats() {
		cmd = a.run("", a.core.LoadMoreChats, nil)
	}
	a.chatSel = a.chats[min(max(0, i), len(a.chats)-1)].ID
	a.showChat()
	return cmd
}

func (a *App) showChat() {
	i := a.index(a.chatSel)
	rows := a.lay.chatRows
	a.chatTop = max(0, min(max(a.chatTop, i-rows+1), i))
}

func (a *App) send() tea.Cmd {
	text := a.qualify(strings.TrimSpace(a.input.Value()))
	pic := a.waitingPic()
	if (text == "" && pic == nil) || a.current == "" {
		return nil
	}
	if a.chat.IsRequest() {
		return a.say("Accept the request first: press Esc, then m")
	}
	id := a.current
	if m := a.editing; m != nil {
		if text == "" {
			return nil
		}
		a.cancelCompose()
		if text == m.Text {
			return nil
		}
		return a.run("Edited", func(ctx context.Context) error { return a.core.Edit(ctx, *m, text) }, nil)
	}
	replyTo := ""
	if a.reply != nil {
		replyTo = a.reply.ID
	}
	a.reply = nil
	a.input.Reset()
	delete(a.drafts, id)
	a.view.fromBottom = 0
	if pic != nil {
		return a.sendPic(pic, text, replyTo)
	}
	next := id
	return a.run("", func(ctx context.Context) (err error) {
		next, err = a.core.SendText(ctx, id, text, replyTo)
		return err
	}, func(a *App) tea.Cmd {
		if next != id && a.current == "" { // the first message made a new chat
			return a.openChat(next)
		}
		return nil
	})
}

// qualify marks picked emoji as colourful, so that a heart doesn't arrive as a
// plain text symbol. The marks stay out of the input, where they'd shift the cursor.
func (a *App) qualify(text string) string {
	for short, full := range a.picked {
		text = strings.ReplaceAll(strings.ReplaceAll(text, full, short), short, full)
	}
	return text
}

func (a *App) cancelCompose() {
	if a.editing != nil {
		a.input.SetValue(a.drafts[a.current])
	}
	a.editing, a.reply = nil, nil
}

func (a *App) typed() tea.Cmd {
	if a.current == "" || a.editing != nil {
		return nil
	}
	id, on := a.current, strings.TrimSpace(a.input.Value()) != ""
	return func() tea.Msg { _ = a.core.Type(a.ctx, id, on); return nil }
}

func (a *App) attach(path string) tea.Cmd {
	id, replyTo := a.current, ""
	if a.reply != nil {
		replyTo = a.reply.ID
	}
	a.reply = nil
	a.view.fromBottom = 0
	return tea.Batch(a.say("Preparing the file…"), a.run("", func(ctx context.Context) error {
		m, att, err := media.Prepare(ctx, path)
		if err != nil {
			return err
		}
		return a.core.SendMedia(ctx, id, replyTo, m, att)
	}, nil))
}

func (a *App) record() tea.Cmd {
	if a.recorder != nil || a.current == "" {
		return nil
	}
	r, err := a.lib.Record()
	if err != nil {
		return a.say(err.Error())
	}
	a.recorder = r
	return nil
}

func (a *App) recordingKey(key string) tea.Cmd {
	r := a.recorder
	switch key {
	case "enter", "ctrl+r":
		a.recorder = nil
		id := a.current
		a.view.fromBottom = 0
		return a.run("", func(ctx context.Context) error {
			m, att, err := r.Finish(ctx)
			if err != nil {
				return err
			}
			return a.core.SendMedia(ctx, id, "", m, att)
		}, nil)
	case "esc", "ctrl+c":
		a.recorder = nil
		return a.run("Recording discarded", func(context.Context) error { r.Cancel(); return nil }, nil)
	}
	return nil
}

// Close stops anything still running outside the app.
func (a *App) Close() {
	if a.recorder != nil {
		a.recorder.Cancel()
	}
	a.player.Stop()
	for _, p := range a.pasted {
		p.discard()
	}
}

func (a *App) quit() tea.Cmd { return tea.Quit }

func clockText(d time.Duration) string {
	return fmt.Sprintf("%d:%02d", int(d.Minutes()), int(d.Seconds())%60)
}

func sortStrings(s []string) { slices.Sort(s) }
