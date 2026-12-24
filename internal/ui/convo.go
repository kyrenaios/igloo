package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"igloo/internal/media"
	"igloo/internal/model"
)

// picBox is a picture inside a block, in cells from the block's top-left.
type picBox struct {
	url        string
	x, y, w, h int
	round      bool
}

// voiceBox is the line of a voice message, which plays when clicked.
type voiceBox struct {
	url       string
	row, x, w int
}

type block struct {
	id    string
	key   string
	lines []string
	pics  []picBox
	voice []voiceBox
}

type convo struct {
	blocks     []block
	starts     []int // first row of each block
	total      int
	fromBottom int
	w, h       int
	cache      map[string]block
}

func (c *convo) top() int { return max(0, c.total-c.h-c.fromBottom) }

func (c *convo) maxScroll() int { return max(0, c.total-c.h) }

func (c *convo) scroll(rows int) { c.fromBottom = min(max(0, c.fromBottom+rows), c.maxScroll()) }

// at returns the block at a row of the viewport.
func (c *convo) at(row int) int {
	row += c.top()
	if c.total < c.h {
		row -= c.h - c.total
	}
	for i := len(c.starts) - 1; i >= 0; i-- {
		if row >= c.starts[i] {
			if row < c.starts[i]+len(c.blocks[i].lines) {
				return i
			}
			break
		}
	}
	return -1
}

// voiceAt returns the voice message at a position in the viewport.
func (c *convo) voiceAt(x, y int) string {
	i := c.at(y)
	if i < 0 {
		return ""
	}
	row := y + c.top() - max(0, c.h-c.total) - c.starts[i]
	for _, v := range c.blocks[i].voice {
		if v.row == row && x >= v.x && x < v.x+v.w {
			return v.url
		}
	}
	return ""
}

func (c *convo) index(id string) int {
	for i := range c.blocks {
		if c.blocks[i].id == id {
			return i
		}
	}
	return -1
}

// show scrolls just enough to make a block visible.
func (c *convo) show(i int) {
	if i < 0 {
		return
	}
	from, to := c.starts[i], c.starts[i]+len(c.blocks[i].lines)
	if top := c.top(); from < top {
		c.fromBottom = c.total - c.h - from
	} else if to > top+c.h {
		c.fromBottom = c.total - c.h - min(from, to-c.h)
	}
	c.scroll(0)
}

// set replaces the blocks. Someone reading older messages keeps their place.
func (c *convo) set(blocks []block, w, h int) {
	anchor, below := "", 0
	if c.fromBottom > 0 {
		last := c.top() + c.h - 1
		for i := range c.blocks {
			if c.starts[i] <= last {
				anchor, below = c.blocks[i].id, c.starts[i]+len(c.blocks[i].lines)-1-last
			}
		}
	}
	c.blocks, c.w, c.h, c.total = blocks, w, h, 0
	c.starts = make([]int, len(blocks))
	for i := range blocks {
		c.starts[i] = c.total
		c.total += len(blocks[i].lines)
	}
	if i := c.index(anchor); anchor != "" && i >= 0 {
		c.fromBottom = c.total - (c.starts[i] + len(blocks[i].lines)) + below
	}
	c.scroll(0)
}

type convoInput struct {
	chat     model.Chat
	msgs     []model.Message
	self     int64
	selected string
	busy     bool
	w, h     int
	cellW    int
	cellH    int
	now      time.Time
	play     playing
	levels   map[string][]float64
}

// playing describes the voice message that's loaded in the player.
type playing struct {
	url    string
	paused bool
	pos    time.Duration
}

const voiceBars = 14

// voiceWidth is the size of a voice message's bubble, with room for the time played.
func voiceWidth(text string, ms int) int {
	return 4 + voiceBars + width(text) + 2 + 2*len(duration(ms)) + 3 + 1
}

var barRunes = []rune("▁▂▃▄▅▆▇█")

// bars draws a voice message's loudness: the whole recording at rest, and the
// sound going past while it plays.
func bars(levels []float64, p *playing) string {
	out := make([]rune, voiceBars)
	for i := range out {
		v := 0.0
		switch {
		case p == nil && len(levels) == 0: // not played yet, so the sound isn't known
			v = .45 + .4*math.Sin(float64(i)*1.9)*math.Cos(float64(i)*.7)
		case p == nil:
			from, to := i*len(levels)/voiceBars, (i+1)*len(levels)/voiceBars
			for _, l := range levels[from:max(to, min(from+1, len(levels)))] {
				v = max(v, l)
			}
		case len(levels) == 0:
			t := p.pos.Seconds() * 9
			v = .5 + .5*math.Sin(t+float64(i)*1.3)*math.Cos(t*.6+float64(i)*.8)
		default:
			if j := int(p.pos/media.LevelStep) + i - voiceBars/2; j >= 0 && j < len(levels) {
				v = levels[j]
			}
		}
		out[i] = barRunes[min(len(barRunes)-1, max(0, int(v*float64(len(barRunes)))))]
	}
	return string(out)
}

const runGap = 5 * time.Minute

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

func dayName(t, now time.Time) string {
	switch {
	case sameDay(t, now):
		return "Today"
	case sameDay(t, now.AddDate(0, 0, -1)):
		return "Yesterday"
	case t.Year() == now.Year():
		return t.Format("Monday 2 January")
	}
	return t.Format("2 January 2006")
}

func shortTime(t, now time.Time) string {
	switch {
	case t.IsZero():
		return ""
	case sameDay(t, now):
		return t.Format("15:04")
	case now.Sub(t) < 6*24*time.Hour:
		return t.Format("Mon")
	case t.Year() == now.Year():
		return t.Format("2 Jan")
	}
	return t.Format("Jan 2006")
}

func (c *convo) build(in convoInput, th *theme) {
	if c.cache == nil {
		c.cache = map[string]block{}
	}
	names := map[string]string{}
	lastMine := -1
	for i, m := range in.msgs {
		names[m.ID] = m.SenderName
		if m.SenderID == in.self && !m.System {
			lastMine = i
		}
	}
	hues := th.hues(in.chat, in.msgs, in.self)
	blocks := []block{c.heading(in, th)}
	fresh := make(map[string]block, len(in.msgs))
	for i := range in.msgs {
		m := &in.msgs[i]
		var prev, next *model.Message
		if i > 0 {
			prev = &in.msgs[i-1]
		}
		if i+1 < len(in.msgs) {
			next = &in.msgs[i+1]
		}
		newDay := prev == nil || !sameDay(prev.Time, m.Time)
		first := newDay || prev.SenderID != m.SenderID || prev.System || m.Time.Sub(prev.Time) > runGap
		last := next == nil || next.SenderID != m.SenderID || next.System || next.Time.Sub(m.Time) > runGap || !sameDay(next.Time, m.Time)
		gap := prev != nil && (len(prev.Attachments) > 0 || len(m.Attachments) > 0) // media needs room
		status := ""
		if i == lastMine {
			status = seen(in.chat, m, in.self)
		}
		day := ""
		if newDay {
			day = dayName(m.Time, in.now)
		}
		voice := ""
		for _, a := range m.Attachments {
			if a.Kind == model.KindVoice {
				voice += fmt.Sprint(len(in.levels[a.URL]))
				if a.URL == in.play.url {
					voice += fmt.Sprint(in.play)
				}
			}
		}
		key := fmt.Sprint(m.ID, m.Text, m.Edits, m.Status, m.Error, m.Reactions, len(m.Attachments), m.SenderName, m.ReplyName, m.ReplyText,
			first, last, gap, status, day, voice, hues[m.SenderID], in.selected == m.ID, in.w, in.h, in.cellW, in.cellH)
		b, ok := c.cache[m.ID]
		if !ok || b.key != key {
			b = renderMessage(in, m, hues[m.SenderID], first, last, gap, day, status, th)
			b.key = key
		}
		fresh[m.ID] = b
		blocks = append(blocks, b)
	}
	c.cache = fresh
	c.set(blocks, in.w, in.h)
}

func (c *convo) heading(in convoInput, th *theme) block {
	text := ""
	switch {
	case in.busy:
		text = "Loading messages…"
	case in.chat.Draft:
		text = "Say hello to " + oneLine(in.chat.DisplayTitle())
	case !in.chat.Synced:
		text = "Not loaded yet"
	case in.chat.More:
		text = "Scroll up for older messages"
	default:
		text = "This is where the chat begins"
	}
	return block{id: "\x00top", lines: []string{center(fg(th.dim).Render(text), in.w), strings.Repeat(" ", in.w)}}
}

func center(s string, w int) string {
	return fit(strings.Repeat(" ", max(0, (w-width(s))/2))+s, w)
}

func seen(chat model.Chat, m *model.Message, self int64) string {
	switch m.Status {
	case model.StatusPending:
		return "Sending…"
	case model.StatusFailed:
		return "" // shown on the message itself
	}
	var names []string
	for id, t := range chat.Reads {
		if id != self && !t.Before(m.Time) {
			if u, ok := chat.Member(id); ok {
				names = append(names, oneLine(u.Display()))
			}
		}
	}
	switch {
	case len(names) == 0:
		return "Sent"
	case !chat.Group:
		return "Seen"
	case len(names) == len(chat.Members) && len(names) > 1:
		return "Seen by everyone"
	}
	sortStrings(names)
	return "Seen by " + strings.Join(names, ", ")
}

// picSize fits a picture into maxW×maxH cells, keeping its shape.
func picSize(w, h, maxW, maxH, cellW, cellH int) (int, int) {
	if w <= 0 || h <= 0 {
		w, h = 4, 3
	}
	cols := maxW
	rows := (cols*cellW*h/w + cellH/2) / cellH
	if rows > maxH {
		rows = maxH
		cols = (rows*cellH*w/h + cellW/2) / cellW
	}
	return min(max(cols, 4), maxW), max(rows, 2)
}

func duration(ms int) string { return fmt.Sprintf("%d:%02d", ms/60000, ms/1000%60) }

func renderMessage(in convoInput, m *model.Message, tint hue, first, last, gap bool, day, status string, th *theme) block {
	b := block{id: m.ID}
	mine := m.SenderID == in.self
	selected := in.selected == m.ID
	blank := strings.Repeat(" ", in.w)
	if day != "" {
		label := " " + day + " "
		side := max(0, (in.w-width(label))/2-2)
		b.lines = append(b.lines, blank, center(rule(side, th)+fg(th.dim).Render(label)+rule(side, th), in.w), blank)
	} else if first || gap {
		b.lines = append(b.lines, blank)
	}
	mark := " "
	if selected {
		mark = fg(th.accent).Render("▌")
	}
	if m.System {
		for _, line := range parse(m.Text) {
			for _, l := range wrap(line, in.w-6) {
				b.lines = append(b.lines, mark+center(renderSpans(l, fg(th.dim).Italic(true), th), in.w-1))
			}
		}
		return b
	}
	// put adds a line of known width on the sender's side and returns its column.
	put := func(s string) int {
		w := width(s)
		x := 1
		if mine {
			x = max(1, in.w-w-1)
		}
		b.lines = append(b.lines, fit(mark+strings.Repeat(" ", x-1)+s, in.w))
		return x
	}
	maxW := max(12, min(in.w-6, max(24, in.w*7/10), 84))
	if first && !mine && in.chat.Group {
		put(fg(tint.name).Bold(true).Render(fit(oneLine(m.SenderName), min(maxW, width(oneLine(m.SenderName))))))
	}
	if m.Forwarded {
		put(fg(th.dim).Render("↪ forwarded"))
	}
	base := lipgloss.NewStyle().Background(tint.bubble).Foreground(th.text)

	var body [][]span
	if m.ReplyID != "" {
		quoted := plain(m.ReplyText)
		if quoted == "" {
			quoted = "a message"
		}
		if m.ReplyName != "" {
			quoted = oneLine(m.ReplyName) + ": " + quoted
		}
		if limit := maxW - 6; width(quoted) > limit {
			quoted = strings.TrimRight(fit(quoted, limit), " ")
		}
		body = append(body, []span{{"┃ " + quoted, faint}})
	}
	if m.Text != "" {
		for _, line := range parse(m.Text) {
			body = append(body, wrap(line, maxW-2)...)
		}
	}
	if len(body) > 0 {
		w := 0
		for _, l := range body {
			w = max(w, spansWidth(l))
		}
		for _, l := range body {
			put(base.Render(" ") + renderSpans(l, base, th) + base.Render(strings.Repeat(" ", w-spansWidth(l)+1)))
		}
	}
	for _, a := range m.Attachments {
		renderAttachment(in, a, &b, put, base, maxW, th)
	}
	if len(m.Reactions) > 0 {
		put(reactions(m.Reactions, in.self, th))
	}
	if m.Status == model.StatusFailed {
		put(fg(th.bad).Render(fit("Not sent: "+oneLine(m.Error)+". R retry, D discard", min(in.w-3, width("Not sent: "+oneLine(m.Error)+". R retry, D discard")))))
	}
	if last || selected || status != "" {
		note := m.Time.Format("15:04")
		if m.Edits > 0 {
			note += " · edited"
		}
		if status != "" {
			note += " · " + status
		}
		put(fg(th.dim).Render(strings.TrimRight(fit(note, min(in.w-3, width(note))), " ")))
	}
	return b
}

func reactions(rs []model.Reaction, self int64, th *theme) string {
	var order []string
	n, mine := map[string]int{}, map[string]bool{}
	for _, r := range rs {
		e := oneLine(r.Emoji)
		if n[e] == 0 {
			order = append(order, e)
		}
		n[e]++
		mine[e] = mine[e] || r.UserID == self
	}
	var parts []string
	for _, e := range order {
		s := e
		if n[e] > 1 {
			s += fmt.Sprint(" ", n[e])
		}
		st := lipgloss.NewStyle().Background(th.selected).Foreground(th.text)
		if mine[e] {
			st = st.Foreground(th.accent)
		}
		parts = append(parts, st.Render(" "+s+" "))
	}
	return strings.Join(parts, " ")
}

func renderAttachment(in convoInput, a model.Attachment, b *block, put func(string) int, base lipgloss.Style, maxW int, th *theme) {
	line := func(icon, text string, w int) {
		text = icon + " " + text
		if w == 0 {
			w = min(maxW, width(text)+2)
		}
		put(base.Render(fit(" "+text, w)))
	}
	picture := func(boxW, boxH int) int {
		w, h := picSize(a.Width, a.Height, boxW, boxH, in.cellW, in.cellH)
		x := 0
		row := len(b.lines)
		back := lipgloss.NewStyle()
		if a.Kind != model.KindSticker { // stickers are see-through
			back = back.Background(th.panel)
		}
		for range h {
			x = put(back.Render(strings.Repeat(" ", w)))
		}
		b.pics = append(b.pics, picBox{url: a.Preview(), x: x, y: row, w: w, h: h})
		return w
	}
	boxW, boxH := min(maxW, 46), min(18, max(4, in.h*3/5))
	switch a.Kind {
	case model.KindImage:
		if a.Preview() == "" {
			line("▣", "Photo", 0)
			return
		}
		picture(boxW, boxH)
	case model.KindVideo, model.KindGIF:
		label := "Video"
		if a.Kind == model.KindGIF {
			label, boxW, boxH = "GIF", min(boxW, 30), min(boxH, 10)
		}
		if a.DurationMS > 0 {
			label += "  " + duration(a.DurationMS)
		}
		w := 0
		if a.Preview() != "" {
			w = max(12, picture(boxW, boxH))
		}
		line("▶", label, w)
	case model.KindSticker:
		if a.Preview() == "" {
			line("▣", "Sticker "+oneLine(a.Name), 0)
			return
		}
		picture(min(boxW, 18), min(boxH, 8))
	case model.KindVoice:
		var now *playing
		icon, clock := "▶ ", duration(a.DurationMS)
		if a.URL != "" && a.URL == in.play.url {
			now = &in.play
			clock = duration(int(now.pos.Milliseconds())) + " / " + clock
			if !now.paused {
				icon = "❚❚"
			}
		}
		text := "Voice message"
		if a.Title != "" {
			text = oneLine(a.Title + " · " + a.Subtitle)
		}
		row := len(b.lines)
		if voiceWidth("  "+text, a.DurationMS) > maxW {
			text = "" // the time matters more
		}
		if text != "" {
			text = "  " + text
		}
		// The longest clock's width, so that the bubble doesn't change size.
		w := min(maxW, voiceWidth(text, a.DurationMS))
		s := base.Bold(true).Render(" "+icon+" ") + base.Render(bars(in.levels[a.URL], now)+text+"  "+clock)
		x := put(ansi.Truncate(s, w-1, "…") + base.Render(strings.Repeat(" ", max(1, w-width(s)))))
		b.voice = append(b.voice, voiceBox{a.URL, row, x, w})
	case model.KindFile:
		line("▤", "File: "+oneLine(a.Name), 0)
	case model.KindShare, model.KindLink:
		w := min(maxW, 40)
		if a.Preview() != "" {
			w = max(24, picture(w, min(boxH, 14)))
			w = min(w, maxW)
		}
		title := oneLine(a.Title)
		if title == "" {
			title = oneLine(a.Link)
		}
		put(base.Render(" ") + base.Bold(true).Render(fit(title, w-2)) + base.Render(" "))
		if a.Subtitle != "" {
			for i, l := range wrap([]span{{oneLine(a.Subtitle), 0}}, w-2) {
				if i == 2 {
					break
				}
				put(base.Render(" ") + base.Foreground(th.quiet).Render(fit(spanText(l), w-2)) + base.Render(" "))
			}
		}
	default:
		line("○", oneLine(a.Title), 0)
	}
}

func spanText(line []span) (s string) {
	for _, sp := range line {
		s += sp.text
	}
	return
}
