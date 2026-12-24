package ui

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"igloo/internal/media"
	"igloo/internal/model"
)

func (a *App) key(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	if d := a.dialog(); d != nil {
		return a.dialogKey(d, msg)
	}
	if a.recorder != nil {
		return a.recordingKey(key)
	}
	switch key {
	case "ctrl+c", "ctrl+q":
		return a.open(quitDialog(a))
	case "ctrl+k":
		return a.open(switcher())
	case "ctrl+n":
		return a.open(newChat(a, nil))
	case "ctrl+f":
		return a.open(searchDialog(a))
	case "ctrl+o":
		return a.toggleDetails()
	case "f1":
		return a.open(helpDialog())
	case "tab":
		if a.focus == onInput && a.complete() {
			return nil
		}
		return a.setFocus((a.focus + 1) % 3)
	case "shift+tab":
		return a.setFocus((a.focus + 2) % 3)
	case "pgup":
		return a.page(1)
	case "pgdown":
		return a.page(-1)
	case "ctrl+a":
		if a.chat.IsRequest() {
			return a.accept()
		}
	}
	if a.focus == onInput {
		return a.inputKey(key, msg)
	}
	switch key {
	case "q":
		return a.open(quitDialog(a))
	case "?":
		return a.open(helpDialog())
	case "/":
		return a.open(searchDialog(a))
	case "n":
		return a.open(newChat(a, nil))
	case "I":
		return a.toggleDetails()
	case "A":
		return a.open(aboutDialog(false, time.Now()))
	case ",":
		return a.open(settingsDialog(a))
	case "m":
		return a.chatMenu()
	}
	if a.focus == onChats {
		return a.chatsKey(key)
	}
	return a.messagesKey(key)
}

func (a *App) page(dir int) tea.Cmd {
	if a.focus == onChats {
		return a.moveChat(-dir * max(1, a.lay.chatRows-1))
	}
	cmd := a.scroll(dir * max(1, a.view.h-2))
	if a.focus == onMessages {
		a.selectVisible()
	}
	return cmd
}

// selectVisible moves the selection to a message that's on the screen.
func (a *App) selectVisible() {
	if i := a.view.at(a.view.h / 2); i > 0 {
		a.selected = a.view.blocks[i].id
	}
}

func (a *App) toggleDetails() tea.Cmd {
	on := !a.wantDetails()
	a.details = &on
	return nil
}

func (a *App) chatsKey(key string) tea.Cmd {
	switch key {
	case "j", "down":
		return a.moveChat(1)
	case "k", "up":
		return a.moveChat(-1)
	case "g", "home":
		return a.moveChat(-len(a.chats))
	case "G", "end":
		return a.moveChat(len(a.chats) - 1 - a.index(a.chatSel))
	case "enter", "l", "right":
		return a.openChat(a.chatSel)
	case "i":
		return a.setFocus(onInput)
	case "]":
		a.requests = a.waiting > 0
		a.chatSel, a.chatTop = "", 0
	case "[", "esc":
		if a.requests {
			a.requests = false
			a.chatSel, a.chatTop = "", 0
		}
	}
	return nil
}

func (a *App) messagesKey(key string) tea.Cmd {
	switch key {
	case "j", "down":
		if len(a.msgs) > 0 && a.selected == a.msgs[len(a.msgs)-1].ID && key == "down" {
			return a.setFocus(onInput)
		}
		return a.moveMessage(1)
	case "k", "up":
		return a.moveMessage(-1)
	case "g", "home":
		return a.moveMessage(-len(a.msgs) - 1)
	case "G", "end":
		a.view.fromBottom = 0
		return a.moveMessage(len(a.msgs))
	case "ctrl+u":
		return a.page(1)
	case "ctrl+d":
		return a.page(-1)
	case "h", "left", "esc":
		if a.w < 80 && a.wantDetails() {
			return a.toggleDetails()
		}
		return a.setFocus(onChats)
	case "i":
		return a.setFocus(onInput)
	}
	m := a.message(a.selected)
	if m == nil {
		return nil
	}
	switch key {
	case "r":
		return a.replyTo(m)
	case "e":
		return a.edit(m)
	case "a", "+":
		return a.reactTo(m)
	case "H":
		return a.heart(*m)
	case "o", "enter":
		return a.openMessage(*m)
	case "y":
		return tea.Batch(tea.SetClipboard(m.Text), a.say("Copied"))
	case "s":
		return a.save(*m)
	case "d", "x":
		return a.unsend(m)
	case "R":
		if m.Status == model.StatusFailed {
			return a.retry(*m)
		}
	case "D":
		if m.Status == model.StatusFailed {
			a.core.Discard(*m)
		}
	case "space":
		return a.open(messageMenu(a, *m))
	}
	return nil
}

func (a *App) retry(m model.Message) tea.Cmd {
	return a.run("", func(ctx context.Context) error { return a.core.Retry(ctx, m) }, nil)
}

func (a *App) replyTo(m *model.Message) tea.Cmd {
	if m.System || m.Status != model.StatusSent || a.chat.IsRequest() {
		return a.say("You can't reply to this")
	}
	a.cancelCompose()
	copied := *m
	a.reply = &copied
	return a.setFocus(onInput)
}

func (a *App) edit(m *model.Message) tea.Cmd {
	if err := a.core.CanEdit(*m); err != nil {
		return a.say(capital(err.Error()))
	}
	copied := *m
	a.cancelCompose()
	a.drafts[a.current] = a.input.Value()
	a.editing = &copied
	a.input.SetValue(m.Text)
	a.input.MoveToEnd()
	return a.setFocus(onInput)
}

func (a *App) reactTo(m *model.Message) tea.Cmd {
	if m.System || m.Status != model.StatusSent {
		return a.say("You can't react to this")
	}
	return a.open(reactDialog(a, *m))
}

// heart reacts with a heart at once, or takes it back.
func (a *App) heart(m model.Message) tea.Cmd {
	if m.System || m.Status != model.StatusSent {
		return a.say("You can't react to this")
	}
	return a.react(m, heart)
}

func (a *App) react(m model.Message, emoji string) tea.Cmd {
	return a.run("", func(ctx context.Context) error { return a.core.React(ctx, m, emoji) }, nil)
}

func (a *App) unsend(m *model.Message) tea.Cmd {
	copied := *m
	switch {
	case m.Status == model.StatusFailed:
		a.core.Discard(copied)
		return nil
	case m.SenderID != a.core.Self().ID || m.System || m.Status != model.StatusSent:
		return a.say("You can only unsend your own messages")
	}
	return a.open(confirm("Unsend this message?", "It disappears for everyone in the chat.\n\n"+fit(oneLine(m.Summary()), 50), "Unsend", func(a *App) tea.Cmd {
		return a.run("Unsent", func(ctx context.Context) error { return a.core.Unsend(ctx, copied) }, nil)
	}))
}

func (a *App) inputKey(key string, msg tea.KeyPressMsg) tea.Cmd {
	switch key {
	case "enter":
		return a.send()
	case "esc":
		if a.editing != nil || a.reply != nil {
			a.cancelCompose()
			return nil
		}
		return a.setFocus(onMessages)
	case "up":
		if a.input.Line() == 0 && a.input.LineInfo().RowOffset == 0 && a.input.Value() == "" {
			return a.setFocus(onMessages)
		}
	case "ctrl+t":
		if !a.chat.IsRequest() {
			return a.open(attachDialog(a))
		}
	case "ctrl+r":
		if !a.chat.IsRequest() {
			return a.record()
		}
	case "ctrl+s":
		if !a.chat.IsRequest() {
			return a.stickers()
		}
	case "ctrl+e":
		if !a.chat.IsRequest() {
			return a.open(insertEmoji())
		}
	case "ctrl+l":
		if a.input.Value() == "" {
			for i := len(a.msgs) - 1; i >= 0; i-- {
				if a.msgs[i].SenderID == a.core.Self().ID && !a.msgs[i].System {
					return a.edit(&a.msgs[i])
				}
			}
		}
	}
	if a.chat.IsRequest() {
		if key == "m" {
			return a.chatMenu()
		}
		return nil
	}
	return a.updateInput(msg)
}

func (a *App) updateInput(msg tea.Msg) tea.Cmd {
	before := a.input.Value()
	var cmd tea.Cmd
	a.input, cmd = a.input.Update(msg)
	if a.input.Value() != before {
		cmd = tea.Batch(cmd, a.typed())
	}
	return cmd
}

func (a *App) paste(msg tea.PasteMsg) tea.Cmd {
	if d := a.dialog(); d != nil {
		return a.dialogInput(d, msg)
	}
	if a.current == "" || a.chat.IsRequest() || a.recorder != nil {
		return nil
	}
	return tea.Batch(a.setFocus(onInput), a.updateInput(msg))
}

// complete finishes a half-typed @name at the end of the message.
func (a *App) complete() bool {
	text := a.input.Value()
	at := strings.LastIndexByte(text, '@')
	if at < 0 || !a.chat.Group || strings.ContainsAny(text[at:], " \n") {
		return false
	}
	typed := strings.ToLower(text[at+1:])
	names := []string{}
	for _, u := range a.chat.Members {
		names = append(names, u.Username)
	}
	for _, name := range append(names, "everyone") {
		if name != "" && strings.HasPrefix(strings.ToLower(name), typed) {
			a.input.SetValue(text[:at] + "@" + name + " ")
			a.input.MoveToEnd()
			return true
		}
	}
	return false
}

// openMessage shows a message's media, shared post or link.
func (a *App) openMessage(m model.Message) tea.Cmd {
	if len(m.Attachments) == 0 {
		if l := firstLink(m.Text); l != "" {
			return a.browse(l)
		}
		return a.open(messageMenu(a, m))
	}
	if len(m.Attachments) > 1 {
		d := &dialog{title: "Open which one?"}
		for i, att := range m.Attachments {
			d.items = append(d.items, item{title: fmt.Sprintf("%d. %s", i+1, kindName(att.Kind)), do: func(a *App) tea.Cmd { return a.openAttachment(att) }})
		}
		return a.open(d)
	}
	return a.openAttachment(m.Attachments[0])
}

func kindName(k model.Kind) string {
	return (&model.Message{Attachments: []model.Attachment{{Kind: k}}}).Summary()
}

func (a *App) browse(link string) tea.Cmd {
	if !strings.HasPrefix(link, "https://") && !strings.HasPrefix(link, "http://") {
		return a.say("This link can't be opened")
	}
	return a.open(confirm("Open this link in your browser?", clean(link), "Open", func(a *App) tea.Cmd {
		return a.run("", func(context.Context) error { return media.Launch("xdg-open", link) }, nil)
	}))
}

func (a *App) openAttachment(att model.Attachment) tea.Cmd {
	show := func(ctx context.Context, url string, kind model.Kind) error {
		switch kind {
		case model.KindVideo:
			return a.lib.Open(ctx, url, a.cfg.VideoPlayer)
		case model.KindGIF:
			return a.lib.Open(ctx, url, a.cfg.VideoPlayer, "--loop-file=inf")
		}
		return a.lib.Open(ctx, url, a.cfg.ImageViewer)
	}
	switch att.Kind {
	case model.KindVoice:
		return a.play(att.URL)
	case model.KindShare:
		if a.demo {
			break
		}
		return tea.Batch(a.say("Opening…"), a.run("", func(ctx context.Context) error {
			url, kind, err := a.core.ResolveShare(ctx, att)
			if err != nil {
				return err
			}
			return show(ctx, url, kind)
		}, nil))
	case model.KindLink:
		return a.browse(att.Link)
	case model.KindNotice, model.KindFile:
		return a.say("Open this one in the Instagram app")
	}
	url := att.URL
	if url == "" {
		url = att.PreviewURL
	}
	return tea.Batch(a.say("Opening…"), a.run("", func(ctx context.Context) error { return show(ctx, url, att.Kind) }, nil))
}

// play starts a voice message, or pauses and resumes the one that's loaded.
func (a *App) play(url string) tea.Cmd {
	if url == "" {
		return a.say("This recording isn't available")
	}
	if a.starting == url {
		return nil
	}
	if a.player.Active() {
		if a.player.URL == url {
			a.player.Toggle()
			return nil
		}
		a.player.Stop()
		a.player = nil
	}
	a.starting = url
	start := func() tea.Msg {
		p, err := a.lib.Play(a.ctx, url, a.cfg.VideoPlayer)
		return playMsg{url, p, err}
	}
	if a.levels[url] != nil {
		return start
	}
	return tea.Batch(start, func() tea.Msg {
		levels, err := a.lib.Levels(a.ctx, url)
		if err != nil {
			return nil // the bars then move without following the sound
		}
		return levelsMsg{url, levels}
	})
}

func (a *App) started(msg playMsg) tea.Cmd {
	if msg.url != a.starting { // another one was chosen meanwhile
		msg.player.Stop()
		return nil
	}
	a.starting = ""
	if msg.err != nil {
		return a.say(capital(msg.err.Error()))
	}
	a.player = msg.player
	return nil
}

func (a *App) playing() playing {
	if !a.player.Active() {
		return playing{}
	}
	return playing{a.player.URL, a.player.Paused(), a.player.Position()}
}

func (a *App) save(m model.Message) tea.Cmd {
	if len(m.Attachments) == 0 {
		return a.say("There's no media in this message")
	}
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, "Downloads")
	return a.run("Saved to "+dir, func(ctx context.Context) error {
		saved := false
		for i, att := range m.Attachments {
			url := att.URL
			if url == "" {
				url = att.Preview()
			}
			if url == "" {
				continue
			}
			if _, err := a.lib.Save(ctx, url, dir, fmt.Sprintf("instagram-%s-%d", m.Time.Format("20060102-150405"), i+1)); err != nil {
				return err
			}
			saved = true
		}
		if !saved {
			return fmt.Errorf("there's nothing to save here")
		}
		return nil
	}, nil)
}

// --- Mouse

func (a *App) mouse(msg tea.MouseMsg) tea.Cmd {
	m := msg.Mouse()
	at := image.Pt(m.X, m.Y)
	if d := a.dialog(); d != nil {
		return a.dialogMouse(d, msg, at)
	}
	switch msg.(type) {
	case tea.MouseReleaseMsg:
		a.drag = ""
	case tea.MouseMotionMsg:
		return a.dragTo(at.Y)
	case tea.MouseWheelMsg:
		dir := 0
		switch m.Button {
		case tea.MouseWheelUp:
			dir = 1
		case tea.MouseWheelDown:
			dir = -1
		}
		if at.In(a.lay.chats) {
			a.chatTop -= dir
			if a.chatTop > len(a.chats)-a.lay.chatRows && !a.requests && a.core.MoreChats() {
				return a.run("", a.core.LoadMoreChats, nil)
			}
			return nil
		}
		return a.scroll(3 * dir)
	case tea.MouseClickMsg:
		if m.Button != tea.MouseLeft {
			return nil
		}
		return a.click(at)
	}
	return nil
}

func (a *App) click(at image.Point) tea.Cmd {
	l := a.lay
	switch {
	case l.chats.Dx() > 0 && at.X < l.chats.Max.X && at.Y == 0:
		if a.requests || a.waiting > 0 {
			a.requests = !a.requests
			a.chatSel, a.chatTop = "", 0
		}
		return a.setFocus(onChats)
	case at.In(l.chats):
		if at.X == l.chats.Max.X-1 {
			a.drag = "chats"
			return a.dragTo(at.Y)
		}
		if i := a.chatTop + (at.Y-l.chats.Min.Y)/l.chatH; i < len(a.chats) {
			return a.openChat(a.chats[i].ID)
		}
	case at.In(l.input):
		return a.setFocus(onInput)
	case at.In(l.convo) && a.current != "":
		if at.X == l.convo.Max.X-1 {
			a.drag = "convo"
			return a.dragTo(at.Y)
		}
		i := a.view.at(at.Y - l.convo.Min.Y)
		if i <= 0 {
			return nil
		}
		id := a.view.blocks[i].id
		again := id == a.selected
		a.selected = id
		a.setFocus(onMessages)
		if url := a.view.voiceAt(at.X-l.convo.Min.X, at.Y-l.convo.Min.Y); url != "" {
			return a.play(url)
		}
		if m := a.message(id); again && m != nil {
			return a.openMessage(*m)
		}
	case a.w < 80 && at.Y == 0 && l.convo.Dx() > 0:
		return a.setFocus(onChats)
	}
	return nil
}

// dragTo moves the scrollbar being dragged so its middle is at row y.
func (a *App) dragTo(y int) tea.Cmd {
	share := func(r image.Rectangle, view, total int) float64 {
		_, size := thumb(r.Dy(), 0, view, total)
		if size == 0 || r.Dy() == size {
			return 0
		}
		return min(1, max(0, (float64(y-r.Min.Y)-float64(size)/2)/float64(r.Dy()-size)))
	}
	switch a.drag {
	case "chats":
		hidden := len(a.chats) - a.lay.chatRows
		a.chatTop = max(0, int(share(a.lay.chats, a.lay.chatRows, len(a.chats))*float64(hidden)+.5))
	case "convo":
		limit := a.view.maxScroll()
		target := limit - int(share(a.lay.convo, a.view.h, a.view.total)*float64(limit)+.5)
		return a.scroll(target - a.view.fromBottom)
	}
	return nil
}

func (a *App) dialogMouse(d *dialog, msg tea.MouseMsg, at image.Point) tea.Cmd {
	m := msg.Mouse()
	switch msg.(type) {
	case tea.MouseWheelMsg:
		if m.Button == tea.MouseWheelUp {
			d.move(-1)
		} else if m.Button == tea.MouseWheelDown {
			d.move(1)
		}
	case tea.MouseClickMsg:
		if !at.In(image.Rect(d.x, d.y, d.x+d.w, d.y+d.h)) {
			a.closeDialog()
			return nil
		}
		if i := d.top + at.Y - d.listY; at.Y >= d.listY && at.Y < d.listY+d.listH && !d.items[i].header {
			again := i == d.sel
			d.sel = i
			if d.preview && !again {
				return nil
			}
			if d.toggle != nil {
				d.toggle(a, d, &d.items[i])
				return nil
			}
			if d.submit == nil || d.items[i].do != nil {
				return a.choose(d)
			}
		}
	}
	return nil
}
