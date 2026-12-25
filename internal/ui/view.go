package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"igloo/internal/backend"
	"igloo/internal/model"
)

// layout is where everything is on the screen. Empty rectangles aren't shown.
type layout struct {
	picW, picH                   int             // the preview of a pasted picture
	chats, convo, details, input image.Rectangle // contents, without headers
	chatRows, chatH              int             // chats that fit, and rows for each
	seps                         []int           // columns with a dividing line
}

const headH = 2

func (a *App) wantDetails() bool {
	if a.details != nil {
		return *a.details && a.current != ""
	}
	return a.w >= 120 && a.current != ""
}

func (a *App) arrange() {
	l := layout{chatH: 3}
	if a.h < 30 {
		l.chatH = 2
	}
	body := max(1, a.h-1)
	pane := func(x0, x1 int) image.Rectangle { return image.Rect(x0, headH, max(x0, x1), body) }
	details := a.wantDetails()
	left, right := 0, a.w
	switch {
	case a.w < 80:
		switch {
		case details:
			l.details = pane(0, a.w)
		case a.current == "" || a.focus == onChats:
			l.chats = pane(0, a.w)
		default:
			l.convo = pane(0, a.w)
		}
	default:
		if a.w >= 120 || !details {
			left = min(38, max(28, a.w*3/10))
			l.chats = pane(0, left)
			l.seps = append(l.seps, left)
			left++
		}
		if details {
			right = a.w - min(34, a.w/3)
			l.details = pane(right+1, a.w)
			l.seps = append(l.seps, right)
		}
		l.convo = pane(left, right)
	}
	l.chatRows = max(1, l.chats.Dy()/l.chatH)
	if l.convo.Dx() > 0 && a.current != "" {
		a.input.SetWidth(max(4, l.convo.Dx()-4))
		h := a.input.Height()
		if a.recorder != nil {
			h = 1
		}
		h = min(h, max(1, l.convo.Dy()/2))
		if a.recorder == nil && !a.chat.IsRequest() {
			l.picW, l.picH = a.picPreview(l.convo.Dx(), l.convo.Dy()-h-4)
		}
		l.input = image.Rect(l.convo.Min.X, body-h-1-l.picH, l.convo.Max.X, body)
		l.convo.Max.Y = l.input.Min.Y
		if a.reply != nil || a.editing != nil || len(a.core.Typing(a.current)) > 0 {
			l.convo.Max.Y--
		}
		l.convo.Max.Y = max(l.convo.Min.Y+1, l.convo.Max.Y)
	}
	a.lay = l
	if a.current != "" && l.convo.Dx() > 0 {
		a.view.build(convoInput{chat: a.chat, msgs: a.msgs, self: a.core.Self().ID, selected: a.selected, busy: a.core.Busy(a.current),
			w: l.convo.Dx() - 1, h: l.convo.Dy(), cellW: a.cellW, cellH: a.cellH, now: time.Now(), play: a.playing(), levels: a.levels}, a.th)
	}
	a.chatTop = max(0, min(a.chatTop, len(a.chats)-l.chatRows))
}

// pic is a picture on the screen, with the area it may be drawn in.
type pic struct {
	url   string
	at    image.Rectangle
	clip  image.Rectangle
	round bool
}

// placed lists every picture that's visible.
func (a *App) placed() (out []pic) {
	add := func(p pic) {
		if !p.at.Intersect(p.clip).Empty() {
			out = append(out, p)
		}
	}
	if r := a.lay.chats; r.Dx() > 0 && a.avatars() {
		for i := range a.lay.chatRows {
			if c := a.chatTop + i; c < len(a.chats) {
				x, y := r.Min.X+1, r.Min.Y+i*a.lay.chatH
				add(pic{url: a.chats[c].AvatarURL, at: image.Rect(x, y, x+4, y+2), clip: r, round: true})
			}
		}
	}
	if r := a.lay.convo; r.Dx() > 0 && a.current != "" {
		top := a.view.top() - max(0, a.view.h-a.view.total)
		for i, b := range a.view.blocks {
			y := r.Min.Y + a.view.starts[i] - top
			if y >= r.Max.Y || y+len(b.lines) <= r.Min.Y {
				continue
			}
			for _, p := range b.pics {
				add(pic{url: p.url, at: image.Rect(r.Min.X+p.x, y+p.y, r.Min.X+p.x+p.w, y+p.y+p.h), clip: r})
			}
		}
	}
	if p := a.waitingPic(); p != nil && a.lay.picW > 0 {
		add(pic{url: p.att.URL, at: a.previewAt(), clip: a.lay.input})
	}
	if r := a.lay.details; r.Dx() > 0 && a.chat.AvatarURL != "" && r.Dy() > 14 {
		w, h := a.bigAvatar()
		x := r.Min.X + (r.Dx()-w)/2
		add(pic{url: a.chat.AvatarURL, at: image.Rect(x, r.Min.Y+1, x+w, r.Min.Y+1+h), clip: r, round: true})
	}
	return out
}

func (a *App) bigAvatar() (w, h int) { return picSize(1, 1, 16, 7, a.cellW, a.cellH) }

// avatars are only worth drawing with real graphics; blocks are too coarse for them.
func (a *App) avatars() bool { return a.cfg.Images == "kitty" }

// circle cuts a picture into a round one.
func circle(src image.Image) image.Image {
	b := src.Bounds()
	n := min(b.Dx(), b.Dy(), 240)
	out := image.NewNRGBA(image.Rect(0, 0, n, n))
	side := min(b.Dx(), b.Dy())
	ox, oy := b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2
	r := float64(n) / 2
	for y := range n {
		for x := range n {
			d := r - math.Hypot(float64(x)+.5-r, float64(y)+.5-r)
			if d <= 0 {
				continue
			}
			c := color.NRGBAModel.Convert(src.At(ox+x*side/n, oy+y*side/n)).(color.NRGBA)
			c.A = uint8(float64(c.A) * min(1, d))
			out.SetNRGBA(x, y, c)
		}
	}
	return out
}

// around splits r into up to four parts that aren't covered by hole.
func around(r, hole image.Rectangle) []image.Rectangle {
	hole = hole.Intersect(r)
	if hole.Empty() {
		return []image.Rectangle{r}
	}
	var out []image.Rectangle
	for _, p := range []image.Rectangle{
		{r.Min, image.Pt(r.Max.X, hole.Min.Y)}, {image.Pt(r.Min.X, hole.Max.Y), r.Max},
		{image.Pt(r.Min.X, hole.Min.Y), image.Pt(hole.Min.X, hole.Max.Y)}, {image.Pt(hole.Max.X, hole.Min.Y), image.Pt(r.Max.X, hole.Max.Y)},
	} {
		if !p.Empty() {
			out = append(out, p)
		}
	}
	return out
}

func (a *App) image(p pic, clip image.Rectangle) (tea.Image, bool) {
	got := a.pics[p.url]
	if got == nil || got.img == nil {
		return tea.Image{}, false
	}
	img, key := got.img, p.url
	if p.round {
		if got.round == nil {
			got.round = circle(got.img)
		}
		img, key = got.round, "round:"+p.url
	}
	return tea.Image{Image: img, Key: key, X: p.at.Min.X, Y: p.at.Min.Y, Width: p.at.Dx(), Height: p.at.Dy(), Clip: &clip}, true
}

func (a *App) View() tea.View {
	v := tea.NewView("")
	v.AltScreen, v.ReportFocus, v.MouseMode = true, true, tea.MouseModeCellMotion
	v.WindowTitle = "Instagram DMs"
	if n := a.unread(); n > 0 {
		v.WindowTitle = fmt.Sprintf("(%d) Instagram DMs", n)
	}
	if a.w < 30 || a.h < 10 {
		v.SetContent(fit("Please make the window bigger", a.w))
		return v
	}
	var cols []string
	body := a.h - 1
	sep := func() {
		cols = append(cols, strings.TrimSuffix(strings.Repeat(fg(a.th.faint).Render("│")+"\n", body), "\n"))
	}
	if a.lay.chats.Dx() > 0 {
		cols = append(cols, a.drawChats(body))
		if a.w >= 80 {
			sep()
		}
	}
	if a.lay.convo.Dx() > 0 {
		cols = append(cols, a.drawConvo(body))
	}
	if a.lay.details.Dx() > 0 {
		if a.w >= 80 {
			sep()
		}
		cols = append(cols, a.drawDetails(body))
	}
	content := lipgloss.JoinHorizontal(lipgloss.Top, cols...) + "\n" + a.drawStatus()

	if d := a.dialog(); d != nil {
		box, cursor, preview := d.draw(a)
		content = lipgloss.NewCompositor(lipgloss.NewLayer(content), lipgloss.NewLayer(box).X(d.x).Y(d.y).Z(1)).Render()
		v.Cursor = cursor
		hole := image.Rect(d.x, d.y, d.x+d.w, d.y+d.h)
		for _, p := range a.placed() {
			for _, part := range around(p.at.Intersect(p.clip), hole) {
				if img, ok := a.image(p, part); ok {
					v.Images = append(v.Images, img)
				}
			}
		}
		if preview != nil {
			at := image.Rect(preview.x, preview.y, preview.x+preview.w, preview.y+preview.h)
			if img, ok := a.image(pic{url: preview.url, at: at}, at); ok {
				v.Images = append(v.Images, img)
			}
		}
	} else {
		hole, top := a.tagArea()
		if !hole.Empty() {
			content = lipgloss.NewCompositor(lipgloss.NewLayer(content), lipgloss.NewLayer(a.drawTags(hole, top)).X(hole.Min.X).Y(hole.Min.Y).Z(1)).Render()
		}
		for _, p := range a.placed() {
			for _, part := range around(p.at.Intersect(p.clip), hole) {
				if img, ok := a.image(p, part); ok {
					v.Images = append(v.Images, img)
				}
			}
		}
		if a.focus == onInput && a.lay.input.Dx() > 0 && a.recorder == nil {
			if c := a.input.Cursor(); c != nil {
				c.Position.X += a.lay.input.Min.X + 3
				c.Position.Y += a.lay.input.Min.Y + 1 + a.lay.picH
				c.Color = a.th.accent
				v.Cursor = c
			}
		}
	}
	v.SetContent(content)
	return v
}

func (a *App) unread() (n int) {
	for _, c := range a.core.Chats(false) {
		if c.Unread && !c.Muted && !(c.ID == a.current && a.isReading()) {
			n++
		}
	}
	return n
}

func (a *App) header(title, right string, w int, active bool) string {
	st := fg(a.th.text).Bold(true)
	if active {
		st = fg(a.th.accent).Bold(true)
	}
	rw := width(right)
	return " " + st.Render(fit(title, max(0, w-rw-2))) + right + " \n" + rule(w, a.th)
}

func initials(name string) string {
	out := ""
	for _, word := range strings.Fields(clean(name)) {
		r := []rune(word)[0]
		if isWord(r) && width(out+string(r)) <= 2 && len(out) < 4 {
			out += strings.ToUpper(string(r))
		}
	}
	if out == "" {
		out = "#"
	}
	return out
}

func (a *App) drawChats(h int) string {
	r, th := a.lay.chats, a.th
	w := r.Dx()
	title, right := "Chats", ""
	if a.requests {
		title, right = "Message requests", fg(th.dim).Render("[ back")
	} else if a.waiting > 0 {
		right = fg(th.warn).Render(fmt.Sprintf("] %d request%s", a.waiting, map[bool]string{true: "", false: "s"}[a.waiting == 1]))
	}
	lines := strings.Split(a.header(title, right, w, a.focus == onChats), "\n")
	bar := th.scrollbar(r.Dy(), a.chatTop*a.lay.chatH, a.lay.chatRows*a.lay.chatH, len(a.chats)*a.lay.chatH, a.focus == onChats)
	now := time.Now()
	for row := range r.Dy() {
		i, part := a.chatTop+row/a.lay.chatH, row%a.lay.chatH
		if i >= len(a.chats) || row/a.lay.chatH >= a.lay.chatRows {
			text := ""
			if len(a.chats) == 0 && row == 1 {
				text = fg(th.dim).Render("  Loading chats…")
				if a.core.Status().State == backend.StateConnected {
					text = fg(th.dim).Render("  No chats yet. Press n to start one.")
				}
			}
			lines = append(lines, fit(text, w-1)+bar[row])
			continue
		}
		c := &a.chats[i]
		st := lipgloss.NewStyle()
		if c.ID == a.chatSel && part < 2 && (a.focus == onChats || c.ID == a.current) {
			st = st.Background(th.selected)
		}
		c.Unread = c.Unread && !(c.ID == a.current && a.isReading())
		tw := w - 8 // left of the scrollbar, right of the avatar
		avatar, text := "    ", ""
		name := oneLine(c.DisplayTitle())
		switch part {
		case 0:
			flags := ""
			if c.Pinned {
				flags += " ⚲"
			}
			if c.Muted {
				flags += " ∅"
			}
			when := flags + " " + shortTime(c.Activity, now)
			ns, ts := st.Foreground(th.text), st.Foreground(th.dim)
			if c.Unread {
				ns, ts = ns.Bold(true), ts.Foreground(th.accent)
			}
			text = ns.Render(fit(name, tw-width(when))) + ts.Render(when)
			avatar = st.Foreground(th.initials(name)).Bold(true).Render(fit(" "+initials(name), 4))
		case 1:
			avatar = st.Render(avatar)
			snippet, ss, dot := plain(c.Snippet), st.Foreground(th.dim), " "
			if len(a.core.Typing(c.ID)) > 0 {
				snippet, ss = "typing…", st.Foreground(th.good)
			}
			if c.Unread {
				if !c.Muted {
					ss = ss.Foreground(th.text)
				}
				dot = "●"
			}
			text = ss.Render(fit(snippet, tw-2)) + st.Foreground(th.accent).Render(" "+dot)
		}
		if part > 1 {
			lines = append(lines, strings.Repeat(" ", w-1)+bar[row])
			continue
		}
		lines = append(lines, st.Render(" ")+avatar+st.Render(" ")+text+st.Render(" ")+bar[row])
	}
	return finish(lines, h, w)
}

func finish(lines []string, h, w int) string {
	for len(lines) < h {
		lines = append(lines, strings.Repeat(" ", w))
	}
	return strings.Join(lines[:h], "\n")
}

func (a *App) drawConvo(h int) string {
	r, th := a.lay.convo, a.th
	w := r.Dx()
	if a.current == "" {
		lines := make([]string, 0, h)
		for range h/2 - 2 {
			lines = append(lines, strings.Repeat(" ", w))
		}
		lines = append(lines, center(fg(th.accent).Bold(true).Render("Your messages"), w), strings.Repeat(" ", w),
			center(fg(th.dim).Render("enter opens a chat · n starts one · ? shows all keys"), w))
		return finish(lines, h, w)
	}
	sub := ""
	switch {
	case a.chat.IsRequest():
		sub = fg(th.warn).Render("message request")
	case a.chat.Group:
		sub = fg(th.dim).Render(fmt.Sprintf("%d people", len(a.chat.Members)+1))
	case len(a.chat.Members) == 1 && a.chat.Members[0].Username != "":
		sub = fg(th.dim).Render("@" + oneLine(a.chat.Members[0].Username))
	}
	if width(sub) > w/2 {
		sub = ""
	}
	title := oneLine(a.chat.DisplayTitle())
	if a.w < 80 {
		title = "‹ " + title
	}
	lines := strings.Split(a.header(title, sub, w, a.focus != onChats), "\n")
	bar := th.scrollbar(r.Dy(), a.view.top(), a.view.h, a.view.total, a.focus == onMessages)
	pad := max(0, r.Dy()-a.view.total)
	rows := make([]string, 0, r.Dy())
	for range pad {
		rows = append(rows, strings.Repeat(" ", w-1))
	}
	top := a.view.top()
	for i, b := range a.view.blocks {
		for j, line := range b.lines {
			if y := a.view.starts[i] + j; y >= top && len(rows) < r.Dy() {
				rows = append(rows, line)
			}
		}
	}
	for i := range r.Dy() {
		if i < len(rows) {
			lines = append(lines, rows[i]+bar[i])
		} else {
			lines = append(lines, strings.Repeat(" ", w-1)+bar[i])
		}
	}
	typing := a.core.Typing(a.current)
	switch {
	case a.editing != nil:
		lines = append(lines, fit(fg(th.warn).Render(" ✎ Editing your message")+fg(th.dim).Render(" · esc cancels"), w))
	case a.reply != nil:
		lines = append(lines, fit(fg(th.link).Render(" ↩ "+oneLine(a.reply.SenderName)+": ")+fg(th.dim).Render(plain(a.reply.Summary())), w))
	case len(typing) > 0:
		verb := " is"
		if len(typing) > 1 {
			verb = " are"
		}
		dots := strings.Repeat(".", 1+int(time.Now().UnixMilli()/500%3))
		lines = append(lines, fit(fg(th.good).Italic(true).Render(" "+oneLine(strings.Join(typing, ", "))+verb+" typing"+dots), w))
	}
	return finish(append(lines, a.drawInput(w)...), h, w)
}

func (a *App) drawInput(w int) []string {
	th := a.th
	lines := []string{rule(w, th)}
	if a.recorder != nil {
		return append(lines, fit(fg(th.bad).Bold(true).Render(" ● Recording "+clockText(time.Since(a.recorder.Started)))+
			fg(th.dim).Render("  enter sends · esc discards"), w))
	}
	if a.chat.IsRequest() {
		return append(lines, fit(fg(th.warn).Render(" › ")+fg(th.dim).Render("Accept this request to reply: ctrl+a accept, m more"), w))
	}
	if a.lay.picH > 0 {
		lines = append(lines, a.drawPreview(w)...)
	}
	mark := fg(th.faint)
	if a.focus == onInput {
		mark = fg(th.accent).Bold(true)
	}
	count := ""
	if n := a.input.Length(); n > model.MaxTextLength*4/5 {
		count = fmt.Sprint(model.MaxTextLength - n)
	}
	rows := strings.Split(unjoin(a.input.View()), "\n")
	for i, row := range rows[:min(len(rows), max(1, a.lay.input.Dy()-1-a.lay.picH))] {
		lead := "   "
		if i == 0 {
			lead = " " + mark.Render("›") + " "
		}
		line := fit(lead+row, w)
		if i == 0 && count != "" {
			line = fit(line, w-width(count)-1) + fg(th.warn).Render(count) + " "
		}
		lines = append(lines, line)
	}
	return lines
}

func (a *App) drawDetails(h int) string {
	r, th := a.lay.details, a.th
	w := r.Dx()
	lines := strings.Split(a.header("Details", "", w, false), "\n")
	add := func(s string) { lines = append(lines, fit(" "+s, w)) }
	if a.chat.AvatarURL != "" && r.Dy() > 14 {
		_, n := a.bigAvatar()
		for range n + 2 {
			add("")
		}
	} else {
		add("")
	}
	for _, l := range wrap([]span{{oneLine(a.chat.DisplayTitle()), 0}}, w-2) {
		lines = append(lines, center(fg(th.text).Bold(true).Render(spanText(l)), w))
	}
	if !a.chat.Group && len(a.chat.Members) == 1 {
		lines = append(lines, center(fg(th.dim).Render("@"+oneLine(a.chat.Members[0].Username)), w))
	}
	var flags []string
	if a.chat.Pinned {
		flags = append(flags, "pinned")
	}
	if a.chat.Muted {
		flags = append(flags, "muted")
	}
	if len(flags) > 0 {
		lines = append(lines, center(fg(th.warn).Render(strings.Join(flags, " · ")), w))
	}
	add("")
	keys := [][2]string{{"m", "chat actions"}, {"/", "search messages"}, {"I", "hide details"}}
	if a.chat.Group {
		add(fg(th.accent).Render("People"))
		hues := th.hues(a.chat, a.msgs, a.core.Self().ID)
		people := append([]model.User{a.core.Self()}, a.chat.Members...)
		room := max(1, h-len(lines)-len(keys)-2)
		for i, u := range people {
			if i == room-1 && len(people) > room {
				add(fg(th.dim).Render(fmt.Sprintf("and %d more", len(people)-i)))
				break
			}
			name := oneLine(u.Display())
			tag := ""
			for _, id := range a.chat.Admins {
				if id != "" && id == u.IGID {
					tag = " admin"
				}
			}
			add(fg(hues[u.ID].name).Render(fit(name, min(width(name), w-10))) + fg(th.dim).Render(tag))
		}
		add("")
	}
	for _, k := range keys {
		add(fg(th.link).Render(k[0]) + "  " + fg(th.dim).Render(k[1]))
	}
	return finish(lines, h, w)
}

func (a *App) drawStatus() string {
	th := a.th
	st := a.core.Status()
	left := ""
	switch st.State {
	case backend.StateConnected:
		left = fg(th.good).Render("●") + " Connected"
	case backend.StateConnecting:
		left = fg(th.warn).Render("◌") + " Connecting…"
	case backend.StateReconnecting:
		left = fg(th.warn).Render("◌") + " Reconnecting…"
	case backend.StateStopped:
		left = fg(th.bad).Render("■ Stopped")
	}
	if a.demo {
		left = fg(th.link).Bold(true).Render("DEMO") + " " + left
	}
	if !a.core.Receipts() {
		left += fg(th.dim).Render(" · receipts off")
	} else if a.core.ReceiptsPaused() {
		left += fg(th.warn).Render(" · receipts paused")
	}
	hint := map[focus]string{
		onChats:    "enter open · n new · m actions · / search · ? help",
		onMessages: "r reply · a react · H heart · o open · i write · ? help",
		onInput:    "enter send · ^E emoji · ^T file · ^R voice · ^S sticker · esc back",
	}[a.focus]
	if a.tags() != nil {
		hint = "↑ ↓ choose · enter tag · esc close"
	}
	used, limit := a.core.RequestStats()
	count := fmt.Sprintf("%d/%d", used, limit)
	right := fg(th.dim).Render(hint + "  " + count)
	if a.toast != "" {
		right = fg(th.warn).Render(a.toast)
	} else if width(left)+width(right)+3 > a.w {
		right = fg(th.dim).Render(count)
	}
	room := a.w - width(left) - 3
	right = strings.TrimRight(fit(right, min(width(right), room)), " ")
	gap := max(1, a.w-2-width(left)-width(right))
	return fit(" "+left+strings.Repeat(" ", gap)+right, a.w)
}
