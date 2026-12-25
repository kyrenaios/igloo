package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"igloo/internal/config"
	"igloo/internal/core"
	"igloo/internal/emoji"
	"igloo/internal/media"
	"igloo/internal/model"
)

func confirm(title, body, verb string, do func(*App) tea.Cmd) *dialog {
	return &dialog{title: title, body: body, items: []item{
		{title: verb, danger: true, do: do}, {title: "Cancel", do: func(*App) tea.Cmd { return nil }}}}
}

func quitDialog(a *App) *dialog {
	body := ""
	unsent := a.current != "" && a.editing == nil && strings.TrimSpace(a.input.Value()) != ""
	unsent = unsent || len(a.pasted) > 0
	for id, text := range a.drafts {
		unsent = unsent || (id != a.current && strings.TrimSpace(text) != "")
	}
	if unsent {
		body = "You have an unsent message, which will be lost."
	}
	d := confirm("Quit?", body, "Quit", func(a *App) tea.Cmd { return a.quit() })
	d.quit, d.width, d.footer = true, 48, "enter choose · esc stay"
	return d
}

func prompt(a *App, title, placeholder, value string, do func(*App, string) tea.Cmd) *dialog {
	return &dialog{title: title, input: newInput(placeholder, value, a.th), footer: "enter confirm · esc cancel",
		submit: func(a *App, _ *dialog, v string) tea.Cmd {
			if v == "" {
				return nil
			}
			a.closeDialog()
			return do(a, v)
		}}
}

func stoppedDialog(st core.Status) *dialog {
	d := &dialog{title: "Stopped", body: oneLine(capital(st.Detail)) +
		"\n\nNothing more will be sent to Instagram until you restart the app. You can still read stored messages."}
	if st.URL != "" {
		d.items = append(d.items, item{title: "Open Instagram in your browser", do: func(a *App) tea.Cmd {
			return a.run("", func(context.Context) error { return media.Launch("xdg-open", st.URL) }, nil)
		}})
	}
	d.items = append(d.items, item{title: "Keep reading offline", do: func(*App) tea.Cmd { return nil }},
		item{title: "Quit", do: func(a *App) tea.Cmd { return a.quit() }})
	return d
}

var helpText = [][2]string{
	{"", "Everywhere"},
	{"ctrl+k", "jump to a chat"}, {"ctrl+n", "new chat or group"}, {"tab, ctrl+g", "there: mark people, then create the group"}, {"ctrl+f", "search messages"}, {"ctrl+o", "show or hide details"},
	{"tab", "next pane"}, {"pgup pgdn", "scroll"}, {"f1", "this help"}, {"ctrl+c", "quit"},
	{"", "Chats and messages"},
	{"j k g G", "move, first, last (arrows work too)"}, {"/", "search messages"}, {"m", "chat actions: mute, pin, rename…"},
	{",", "settings"}, {"A", "about igloo"}, {"i", "write a message"}, {"I", "show or hide details"}, {"q", "quit"},
	{"", "Chats"},
	{"enter", "open"}, {"] [", "message requests, and back"},
	{"", "Messages"},
	{"r", "reply"}, {"a", "react"}, {"H", "react with " + heart + ", or take it back"}, {"e", "edit"}, {"d", "unsend"}, {"o enter", "open media or link, play or pause voice"}, {"s", "save media"},
	{"y", "copy text"}, {"space", "all actions"}, {"R D", "retry or discard a failed message"},
	{"", "Writing"},
	{"enter", "send"}, {"alt+enter ctrl+j", "new line"}, {"ctrl+t", "send a photo, video or audio file"}, {"ctrl+v", "paste text or a picture"}, {"ctrl+r", "record a voice message"},
	{"@", "tag someone in a group"}, {"ctrl+s", "stickers"}, {"ctrl+e", "emoji"}, {"ctrl+l", "edit your last message (when empty)"}, {"esc", "back to messages"},
	{"", "Mouse"},
	{"click", "select; click again to open; voice plays at once"}, {"drag", "move a scrollbar"},
	{"", "Formatting"},
	{"*bold* _italic_", "also ~strike~ and `code`"},
}

func helpDialog() *dialog {
	d := &dialog{title: "Keys", footer: "j k scroll · esc close", width: 64}
	for _, h := range helpText {
		if h[0] == "" {
			d.items = append(d.items, item{title: h[1], header: true})
		} else {
			d.items = append(d.items, item{title: h[1], hint: h[0]})
		}
	}
	d.sel = 1
	return d
}

func matches(query string, texts ...string) bool {
	all := strings.ToLower(strings.Join(texts, " "))
	for _, word := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(all, word) {
			return false
		}
	}
	return true
}

func chatItem(c model.Chat) item {
	hint := ""
	if c.Unread {
		hint = "●"
	}
	if !c.Group && len(c.Members) == 1 {
		hint = strings.TrimSpace("@" + c.Members[0].Username + " " + hint)
	}
	return item{title: c.DisplayTitle(), hint: hint, do: func(a *App) tea.Cmd {
		a.requests = c.IsRequest()
		return a.openChat(c.ID)
	}}
}

func switcher() *dialog {
	th := newTheme()
	return &dialog{title: "Jump to", input: newInput("Type a name", "", th), filter: func(a *App, q string) (out []item) {
		for _, c := range append(a.core.Chats(false), a.core.Chats(true)...) {
			names := []string{c.DisplayTitle()}
			for _, m := range c.Members {
				names = append(names, m.Username, m.Name)
			}
			if matches(q, names...) {
				out = append(out, chatItem(c))
			}
		}
		return out
	}}
}

func searchDialog(a *App) *dialog {
	return &dialog{title: "Search messages", width: 76, input: newInput("Words to find", "", a.th),
		footer: "searches messages this app has loaded · enter jump · esc close",
		filter: func(a *App, q string) (out []item) {
			if len([]rune(strings.TrimSpace(q))) < 2 {
				return nil
			}
			found, err := a.core.Search(strings.TrimSpace(q))
			if err != nil {
				return []item{{title: err.Error(), header: true}}
			}
			for _, m := range found {
				chat, ok := a.core.Chat(m.ChatID)
				if !ok {
					continue
				}
				out = append(out, item{title: snippetAround(oneLine(m.Text), strings.TrimSpace(q)), hint: oneLine(chat.DisplayTitle()) + " · " + m.Time.Format("2 Jan"),
					do: func(a *App) tea.Cmd {
						cmd := a.openChat(m.ChatID)
						a.selected = m.ID
						a.setFocus(onMessages)
						a.arrange()
						a.view.show(a.view.index(m.ID))
						return cmd
					}})
			}
			return out
		}}
}

// snippetAround starts long text shortly before the match.
func snippetAround(text, q string) string {
	i := strings.Index(strings.ToLower(text), strings.ToLower(q))
	if i < 24 || i > len(text) {
		return text
	}
	start := i - 16
	for start < i && !(text[start] < 0x80 || text[start] >= 0xc0) {
		start++
	}
	return "…" + text[start:]
}

// newChat finds people. With a chat it adds them there instead.
func newChat(a *App, to *model.Chat) *dialog {
	d := &dialog{title: "New chat or group", width: 64, input: newInput("Name or username", "", a.th)}
	if to != nil {
		d.title = "Add someone to " + oneLine(to.DisplayTitle())
	}
	var chosen []model.User
	isChosen := func(u model.User) bool {
		return slices.ContainsFunc(chosen, func(o model.User) bool { return o.ID == u.ID })
	}
	// Enter searches, and opens a chat only while nobody is marked. Ctrl+G is for
	// everyone who's marked, so a search can't create a group by accident.
	hint := func() {
		n := len(chosen)
		switch {
		case to != nil && n > 0:
			d.footer = fmt.Sprintf("ctrl+g add %d · enter search", n)
		case n > 1:
			d.footer = fmt.Sprintf("ctrl+g create a group with %d · enter search", n)
		case n == 1:
			d.footer = "tab mark someone else too, for a group · enter search"
		case to != nil && len(d.items) > 0:
			d.footer = "enter add · tab mark several"
		case to != nil:
			d.footer = "enter search · then tab marks several people"
		case len(d.items) > 0:
			d.footer = "enter start chat · tab mark people for a group"
		default:
			d.footer = "enter search · then tab marks people for a group"
		}
		if d.searched != "" && len(d.items) == 0 {
			d.footer = "Nobody found · " + d.footer
		}
	}
	hint()
	d.toggle = func(a *App, d *dialog, it *item) {
		u := it.value.(model.User)
		if isChosen(u) {
			chosen = slices.DeleteFunc(chosen, func(o model.User) bool { return o.ID == u.ID })
		} else {
			chosen = append(chosen, u)
		}
		it.mark = isChosen(u)
		names := []string{}
		for _, u := range chosen {
			names = append(names, oneLine(u.Display()))
		}
		d.body = ""
		if len(names) > 0 {
			d.body = "With " + strings.Join(names, ", ")
		}
		hint()
	}
	start := func(a *App, users []model.User) tea.Cmd {
		a.closeDialog()
		if to != nil {
			return a.run("Added", func(ctx context.Context) error {
				for _, u := range users {
					if err := a.core.AddMember(ctx, to.ID, u); err != nil {
						return err
					}
				}
				return nil
			}, nil)
		}
		id := ""
		return a.run("", func(ctx context.Context) (err error) {
			id, err = a.core.StartChat(ctx, users)
			return err
		}, func(a *App) tea.Cmd { a.requests = false; return a.openChat(id) })
	}
	d.submit = func(a *App, d *dialog, q string) tea.Cmd {
		if q != d.searched && q != "" { // one request per search, never while typing
			d.searched, d.busy = q, true
			var people []model.User
			return a.run("", func(ctx context.Context) (err error) {
				people, err = a.core.SearchPeople(ctx, q)
				return err
			}, func(a *App) tea.Cmd {
				var items []item
				for _, u := range people {
					items = append(items, item{title: u.Display(), hint: "@" + u.Username, value: u, mark: isChosen(u)})
				}
				d.setItems(items)
				hint()
				return nil
			})
		}
		if len(chosen) > 0 {
			return a.say("Press Ctrl+G when everyone is marked")
		}
		if it := d.current(); it != nil {
			return start(a, []model.User{it.value.(model.User)})
		}
		return nil
	}
	d.finish = func(a *App) tea.Cmd {
		if len(chosen) == 0 || (to == nil && len(chosen) == 1) {
			return a.say("Mark people with Tab first" + map[bool]string{true: ", at least two for a group"}[to == nil])
		}
		return start(a, chosen)
	}
	return d
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func settingsDialog(a *App) *dialog {
	d := &dialog{title: "Settings", footer: "saved in config.toml"}
	if a.cfgPath == "" {
		d.footer = "until you quit"
	}
	add := func(title, option string, on bool, set func(bool)) {
		d.items = append(d.items, item{title: title, hint: onOff(on), do: func(a *App) tea.Cmd {
			set(!on)
			next := settingsDialog(a)
			next.sel = d.sel
			return tea.Batch(a.open(next), a.saveSetting(option, !on))
		}})
	}
	add("Send read receipts", "read_receipts", a.core.Receipts(), a.core.SetReceipts)
	add("Typing notifications", "typing", a.core.TypingEnabled(), a.core.SetTypingEnabled)
	add("Desktop notifications", "notifications", a.cfg.Notifications, func(on bool) { a.cfg.Notifications = on })
	add("Hide notification contents", "hide_notification_contents", a.cfg.HideContents, func(on bool) { a.cfg.HideContents = on })
	add("Terminal bell", "bell", a.cfg.Bell, func(on bool) { a.cfg.Bell = on })
	return d
}

func (a *App) saveSetting(option string, on bool) tea.Cmd {
	if a.cfgPath == "" {
		return nil
	}
	if err := config.Set(a.cfgPath, option, on); err != nil {
		return a.say("Not saved, so only until you quit: " + err.Error())
	}
	return nil
}

func (a *App) accept() tea.Cmd {
	id := a.current
	return a.run("Request accepted", func(ctx context.Context) error { return a.core.Accept(ctx, id) }, func(a *App) tea.Cmd {
		a.requests = false
		return a.openChat(id)
	})
}

func (a *App) chatMenu() tea.Cmd {
	id := a.current
	if a.focus == onChats {
		id = a.chatSel
	}
	chat, ok := a.core.Chat(id)
	if !ok {
		return nil
	}
	d := &dialog{title: oneLine(chat.DisplayTitle())}
	act := func(title, note string, fn func(context.Context) error) {
		d.items = append(d.items, item{title: title, do: func(a *App) tea.Cmd { return a.run(note, fn, nil) }})
	}
	ask := func(title, question, body string, note string, fn func(context.Context) error) {
		d.items = append(d.items, item{title: title, danger: true, do: func(a *App) tea.Cmd {
			return a.open(confirm(question, body, title, func(a *App) tea.Cmd { return a.run(note, fn, nil) }))
		}})
	}
	if chat.IsRequest() {
		d.items = append(d.items, item{title: "Accept request", do: func(a *App) tea.Cmd {
			return a.run("Request accepted", func(ctx context.Context) error { return a.core.Accept(ctx, id) }, nil)
		}})
	} else if !chat.Draft {
		if chat.Pinned {
			act("Unpin", "Unpinned", func(ctx context.Context) error { return a.core.Pin(ctx, id, false) })
		} else {
			act("Pin", "Pinned", func(ctx context.Context) error { return a.core.Pin(ctx, id, true) })
		}
		if chat.Muted {
			act("Unmute", "Unmuted", func(ctx context.Context) error { return a.core.Mute(ctx, id, false) })
		} else {
			act("Mute", "Muted", func(ctx context.Context) error { return a.core.Mute(ctx, id, true) })
		}
	}
	if chat.Group {
		d.items = append(d.items,
			item{title: "Rename group", do: func(a *App) tea.Cmd {
				return a.open(prompt(a, "Rename group", "New name", chat.Title, func(a *App, name string) tea.Cmd {
					return a.run("Renamed", func(ctx context.Context) error { return a.core.Rename(ctx, id, name) }, nil)
				}))
			}},
			item{title: "Change group photo", do: func(a *App) tea.Cmd {
				return a.open(pathDialog(a, "Choose a group photo", []string{".jpg", ".jpeg", ".png", ".webp"}, func(a *App, path string) tea.Cmd {
					return a.run("Photo changed", func(ctx context.Context) error {
						data, err := media.GroupPhoto(path)
						if err != nil {
							return err
						}
						return a.core.SetPhoto(ctx, id, data)
					}, nil)
				}))
			}})
		if chat.AvatarURL != "" {
			ask("Remove group photo", "Remove the group photo?", "Everyone in the group sees this.", "Photo removed", func(ctx context.Context) error { return a.core.SetPhoto(ctx, id, nil) })
		}
		d.items = append(d.items, item{title: "Add someone", do: func(a *App) tea.Cmd { return a.open(newChat(a, &chat)) }},
			item{title: "Remove someone", do: func(a *App) tea.Cmd { return a.open(removeDialog(chat)) }})
		ask("Leave group", "Leave this group?", "You stop getting its messages, and the chat is removed here.", "You left the group", func(ctx context.Context) error { return a.core.Leave(ctx, id) })
	} else if len(chat.Members) == 1 {
		u := chat.Members[0]
		ask("Block "+oneLine(u.Display()), "Block "+oneLine(u.Display())+"?", "They can't message you or see your profile.", "Blocked", func(ctx context.Context) error { return a.core.Block(ctx, u, true) })
		act("Unblock", "Unblocked", func(ctx context.Context) error { return a.core.Block(ctx, u, false) })
	}
	ask("Delete chat", "Delete this chat?", "This removes it from your Instagram account, not only here. Others keep their copy.", "Deleted", func(ctx context.Context) error { return a.core.Delete(ctx, id) })
	return a.open(d)
}

func removeDialog(chat model.Chat) *dialog {
	d := &dialog{title: "Remove someone"}
	for _, u := range chat.Members {
		d.items = append(d.items, item{title: u.Display(), hint: "@" + u.Username, do: func(a *App) tea.Cmd {
			return a.open(confirm("Remove "+oneLine(u.Display())+"?", "They leave the group.", "Remove", func(a *App) tea.Cmd {
				return a.run("Removed", func(ctx context.Context) error { return a.core.RemoveMember(ctx, chat.ID, u) }, nil)
			}))
		}})
	}
	return d
}

const heart = "❤" // without a variation selector, as reactions need it

var quickReactions = []string{heart, "😂", "😮", "😢", "😡", "👍", "🔥", "👏", "🎉", "🙏", "💯", "👀"}

func reactDialog(a *App, m model.Message) *dialog {
	mine := ""
	for _, r := range m.Reactions {
		if r.UserID == a.core.Self().ID {
			mine = r.Emoji
		}
	}
	return emojiDialog("React", "enter react · same one again removes it", mine, func(a *App, e emoji.Emoji) tea.Cmd {
		return a.react(m, e.Text)
	})
}

// insertEmoji adds an emoji to the message being written.
func insertEmoji() *dialog {
	return emojiDialog("Emoji", "enter insert · esc close", "", func(a *App, e emoji.Emoji) tea.Cmd {
		a.picked[e.Text] = e.Full
		a.input.InsertString(e.Text)
		return a.typed()
	})
}

// emojiDialog finds an emoji by description, or lets you browse them all.
func emojiDialog(title, footer, marked string, use func(*App, emoji.Emoji) tea.Cmd) *dialog {
	return &dialog{title: title, width: 46, input: newInput("Describe it: laugh, party, thumbs up…", "", newTheme()),
		footer: footer,
		filter: func(a *App, q string) (out []item) {
			add := func(e emoji.Emoji) {
				out = append(out, item{title: e.Text + strings.Repeat(" ", max(1, 4-width(clean(e.Text)))) + e.Name, mark: e.Text == marked, do: func(a *App) tea.Cmd { return use(a, e) }})
			}
			q = strings.ReplaceAll(strings.TrimSpace(q), "\ufe0f", "")
			if q != "" {
				for _, e := range emoji.All {
					if e.Text == q { // the emoji itself was typed or pasted
						add(e)
						return out
					}
				}
				for _, e := range emoji.Search(q) {
					add(e)
				}
				return out
			}
			out = append(out, item{title: "Often used", header: true})
			for _, quick := range quickReactions {
				for _, e := range emoji.All {
					if e.Text == quick {
						add(e)
					}
				}
			}
			group := ""
			for _, e := range emoji.All {
				if e.Group != group {
					group = e.Group
					out = append(out, item{title: group, header: true})
				}
				add(e)
			}
			return out
		}}
}

func messageMenu(a *App, m model.Message) *dialog {
	d := &dialog{title: "Message", body: strings.TrimRight(fit(oneLine(m.Summary()), 54), " ")}
	add := func(title, key string, danger bool, do func(*App) tea.Cmd) {
		d.items = append(d.items, item{title: title, hint: key, danger: danger, do: do})
	}
	if m.Status == model.StatusFailed {
		add("Try again", "R", false, func(a *App) tea.Cmd { return a.retry(m) })
		add("Discard", "D", true, func(a *App) tea.Cmd { a.core.Discard(m); return nil })
		return d
	}
	if len(m.Attachments) > 0 || firstLink(m.Text) != "" {
		add("Open", "o", false, func(a *App) tea.Cmd { return a.openMessage(m) })
	}
	if len(m.Attachments) > 0 {
		add("Save to Downloads", "s", false, func(a *App) tea.Cmd { return a.save(m) })
	}
	if !m.System {
		add("Reply", "r", false, func(a *App) tea.Cmd { return a.replyTo(&m) })
		add("React", "a", false, func(a *App) tea.Cmd { return a.reactTo(&m) })
		add("React with "+heart, "H", false, func(a *App) tea.Cmd { return a.heart(m) })
	}
	if m.Text != "" {
		add("Copy text", "y", false, func(a *App) tea.Cmd { return tea.Batch(tea.SetClipboard(m.Text), a.say("Copied")) })
	}
	if a.core.CanEdit(m) == nil {
		add("Edit", "e", false, func(a *App) tea.Cmd { return a.edit(&m) })
	}
	if m.SenderID == a.core.Self().ID && !m.System {
		add("Unsend", "d", true, func(a *App) tea.Cmd { return a.unsend(&m) })
	}
	if len(m.Reactions) > 0 {
		add("Who reacted", "", false, func(a *App) tea.Cmd { return a.open(whoReacted(a, m)) })
	}
	return d
}

func whoReacted(a *App, m model.Message) *dialog {
	d := &dialog{title: "Reactions", footer: "esc close"}
	for _, r := range m.Reactions {
		name := "Someone"
		if u, ok := a.chat.Member(r.UserID); ok {
			name = u.Display()
		} else if r.UserID == a.core.Self().ID {
			name = "You"
		}
		d.items = append(d.items, item{title: r.Emoji + "  " + name})
	}
	return d
}

var mediaTypes = []string{".jpg", ".jpeg", ".png", ".gif", ".webp", ".mp4", ".mov", ".mkv", ".webm", ".m4v", ".avi", ".mp3", ".m4a", ".ogg", ".opus", ".wav", ".flac"}

func attachDialog(a *App) *dialog {
	return pathDialog(a, "Send a photo, video or audio file", mediaTypes, func(a *App, path string) tea.Cmd { return a.attach(path) })
}

// pathDialog browses folders as you type a path.
func pathDialog(a *App, title string, types []string, use func(*App, string) tea.Cmd) *dialog {
	home, _ := os.UserHomeDir()
	start := filepath.Join(home, "Pictures")
	if info, err := os.Stat(start); err != nil || !info.IsDir() {
		start = home
	}
	d := &dialog{title: title, width: 76, input: newInput("", start+"/", a.th), footer: "enter open folder or send file · you can paste a path"}
	full := func(p string) string {
		if rest, ok := strings.CutPrefix(p, "~"); ok {
			return home + rest
		}
		return p
	}
	list := func(q string) (out []item) {
		dir, part := filepath.Split(full(q))
		if dir == "" {
			return nil
		}
		entries, _ := os.ReadDir(dir)
		if dir != "/" {
			out = append(out, item{title: "..", value: filepath.Dir(filepath.Clean(dir)) + "/"})
		}
		var files []item
		for _, e := range entries {
			name := e.Name()
			if (strings.HasPrefix(name, ".") && !strings.HasPrefix(part, ".")) || !strings.Contains(strings.ToLower(name), strings.ToLower(part)) {
				continue
			}
			path := filepath.Join(dir, name)
			info, err := os.Stat(path)
			if err != nil {
				continue
			}
			if info.IsDir() {
				out = append(out, item{title: name + "/", value: path + "/"})
			} else if slices.Contains(types, strings.ToLower(filepath.Ext(name))) {
				files = append(files, item{title: name, hint: size(info.Size()), value: path})
			}
		}
		return append(out, files...)
	}
	d.filter = func(a *App, q string) []item {
		if q == "" {
			q = d.input.Value()
		}
		items := list(q)
		return items
	}
	d.submit = func(a *App, d *dialog, typed string) tea.Cmd {
		path := full(strings.Trim(typed, `'"`))
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			it := d.current()
			if it == nil {
				return a.say("There's nothing here that can be sent")
			}
			path = it.value.(string)
		}
		if strings.HasSuffix(path, "/") {
			d.input.SetValue(strings.Replace(path, "//", "/", 1))
			d.input.CursorEnd()
			d.setItems(list(d.input.Value()))
			d.move(1)
			return nil
		}
		a.closeDialog()
		return use(a, path)
	}
	return d
}

func size(n int64) string {
	switch {
	case n >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%d kB", n/1e3)
	}
	return fmt.Sprintf("%d B", n)
}

func (a *App) stickers() tea.Cmd {
	id, replyTo := a.current, ""
	if a.reply != nil {
		replyTo = a.reply.ID
	}
	var packs []model.StickerPack
	return tea.Batch(a.say("Loading stickers…"), a.run("", func(ctx context.Context) (err error) {
		packs, err = a.core.Stickers(ctx)
		if err == nil && len(packs) == 0 {
			err = errors.New("Instagram returned no stickers")
		}
		return err
	}, func(a *App) tea.Cmd {
		a.toast = ""
		d := &dialog{title: "Stickers", preview: true, width: 40, footer: "enter send · esc close"}
		for _, p := range packs {
			d.items = append(d.items, item{title: p.Name, header: true})
			for _, s := range p.Stickers {
				name := s.Name
				if name == "" {
					name = "Sticker"
				}
				d.items = append(d.items, item{title: name, url: s.URL, do: func(a *App) tea.Cmd {
					a.reply = nil
					a.view.fromBottom = 0
					return a.run("", func(ctx context.Context) error { return a.core.SendSticker(ctx, id, replyTo, s) }, nil)
				}})
			}
		}
		d.sel = 1
		return a.open(d)
	}))
}
