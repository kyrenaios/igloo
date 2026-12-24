package ui

import (
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"
)

// clean makes text from other people safe and measurable. It drops control
// characters, which could otherwise send commands to the terminal, and splits
// joined emoji, whose width terminals disagree about.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case r == '\t':
			return ' '
		case r == 0x200d, r == 0xfe0e, r == 0xfe0f, r == 0x20e3, r >= 0x1f3fb && r <= 0x1f3ff:
			return -1
		case r >= 0xe0000 && r <= 0xe007f: // tags
			return -1
		case r >= 0x10ec00 && r <= 0x10ffff, unicode.IsControl(r):
			return -1
		case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069, r == 0x200e, r == 0x200f, r == 0x2028, r == 0x2029, r == 0xfeff:
			return -1
		}
		return r
	}, s)
}

// unjoin splits joined emoji like clean does, but keeps styling.
func unjoin(s string) string {
	return strings.NewReplacer("\u200d", "", "\ufe0e", "", "\ufe0f", "", "\u20e3", "").Replace(s)
}

func oneLine(s string) string { return strings.Join(strings.Fields(clean(s)), " ") }

func width(s string) int { return ansi.StringWidth(s) }

// fit cuts or pads styled text to exactly w cells.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	return s + strings.Repeat(" ", max(0, w-width(s)))
}

type format uint8

const (
	bold format = 1 << iota
	italic
	strike
	code
	mention
	link
	quote
	faint
)

type span struct {
	text string
	f    format
}

var markers = []struct {
	mark string
	f    format
}{{"*", bold}, {"_", italic}, {"~", strike}, {"`", code}}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// parse splits a message into lines of formatted spans, using Instagram's
// *bold*, _italic_, ~strike~, `code`, ``` and > markers.
func parse(text string) [][]span {
	var out [][]span
	fenced := false
	for _, line := range strings.Split(clean(text), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			rest := strings.TrimPrefix(strings.TrimSpace(line), "```")
			if inner, ok := strings.CutSuffix(rest, "```"); ok && rest != "" && !fenced {
				out = append(out, []span{{inner, code}})
				continue
			}
			fenced = !fenced
			if rest != "" {
				out = append(out, []span{{rest, code}})
			}
			continue
		}
		if fenced {
			before, closed := strings.CutSuffix(line, "```")
			out = append(out, []span{{before, code}})
			fenced = !closed
			continue
		}
		if q, ok := strings.CutPrefix(line, "> "); ok {
			out = append(out, append([]span{{"▎ ", quote}}, inline(q, quote)...))
			continue
		}
		out = append(out, inline(line, 0))
	}
	return out
}

func inline(s string, base format) (out []span) {
	plain := 0
	flush := func(end int) {
		if end > plain {
			out = append(out, links(s[plain:end], base)...)
		}
	}
	for i := 0; i < len(s); {
		matched := false
		for _, m := range markers {
			if !strings.HasPrefix(s[i:], m.mark) || (i > 0 && isWord(lastRune(s[:i]))) {
				continue
			}
			end := closing(s, i+1, m.mark)
			if end < 0 {
				continue
			}
			flush(i)
			if m.f == code {
				out = append(out, span{s[i+1 : end], base | code})
			} else {
				out = append(out, inline(s[i+1:end], base|m.f)...)
			}
			i = end + 1
			plain, matched = i, true
			break
		}
		if !matched {
			i++
		}
	}
	flush(len(s))
	return out
}

func lastRune(s string) rune {
	r := []rune(s[max(0, len(s)-4):])
	return r[len(r)-1]
}

// closing finds the marker that ends formatting: it follows text and isn't inside a word.
func closing(s string, from int, mark string) int {
	if from >= len(s) || s[from] == ' ' || strings.HasPrefix(s[from:], mark) {
		return -1
	}
	for i := from + 1; i < len(s); i++ {
		if strings.HasPrefix(s[i:], mark) && s[i-1] != ' ' {
			if next := []rune(s[i+1 : min(len(s), i+5)]); len(next) == 0 || !isWord(next[0]) {
				return i
			}
		}
	}
	return -1
}

// links marks web addresses and @names.
func links(s string, base format) (out []span) {
	for len(s) > 0 {
		at, end, f := len(s), len(s), format(0)
		for _, start := range []string{"https://", "http://"} {
			if i := strings.Index(s, start); i >= 0 && i < at {
				at, f = i, link
			}
		}
		if i := strings.IndexByte(s, '@'); i >= 0 && i < at && (i == 0 || s[i-1] == ' ') {
			at, f = i, mention
		}
		if at < len(s) {
			end = at + 1
			for end < len(s) && s[end] != ' ' {
				if f == mention && !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._", rune(s[end])) {
					break
				}
				end++
			}
			for end > at+1 && strings.ContainsRune(".,;:!?)", rune(s[end-1])) {
				end--
			}
			if f == mention && end == at+1 {
				f = 0
			}
		}
		if at > 0 {
			out = append(out, span{s[:at], base})
		}
		if at < len(s) {
			out = append(out, span{s[at:end], base | f})
		}
		s = s[end:]
	}
	return out
}

// firstLink returns the first web address in a message.
func firstLink(text string) string {
	for _, line := range parse(text) {
		for _, s := range line {
			if s.f&link != 0 {
				return s.text
			}
		}
	}
	return ""
}

// plain is a one-line version of a message without its formatting markers.
func plain(text string) string {
	var b strings.Builder
	for _, line := range parse(text) {
		for _, s := range line {
			if s.f != quote || s.text != "▎ " {
				b.WriteString(s.text)
			}
		}
		b.WriteByte(' ')
	}
	return oneLine(b.String())
}

type cell struct {
	s string
	w int
	f format
}

// wrap breaks one line of spans at spaces so that it fits in w cells.
func wrap(line []span, w int) [][]span {
	var cells []cell
	for _, sp := range line {
		g := uniseg.NewGraphemes(sp.text)
		for g.Next() {
			cells = append(cells, cell{g.Str(), width(g.Str()), sp.f})
		}
	}
	w = max(w, 2)
	var out [][]span
	for {
		used, end, space := 0, 0, -1
		for end < len(cells) && used+cells[end].w <= w {
			used += cells[end].w
			if cells[end].s == " " {
				space = end
			}
			end++
		}
		if end == len(cells) {
			return append(out, join(cells))
		}
		next := end
		if cells[end].s == " " {
			next = end + 1
		} else if space > 0 {
			end, next = space, space+1
		}
		out = append(out, join(cells[:end]))
		cells = cells[next:]
	}
}

func join(cells []cell) (out []span) {
	for _, c := range cells {
		if n := len(out); n > 0 && out[n-1].f == c.f {
			out[n-1].text += c.s
		} else {
			out = append(out, span{c.s, c.f})
		}
	}
	return out
}

func spansWidth(line []span) (w int) {
	for _, s := range line {
		w += width(s.text)
	}
	return
}

func renderSpans(line []span, base lipgloss.Style, th *theme) string {
	var b strings.Builder
	for _, s := range line {
		st := base
		if s.f&bold != 0 {
			st = st.Bold(true)
		}
		if s.f&italic != 0 {
			st = st.Italic(true)
		}
		if s.f&strike != 0 {
			st = st.Strikethrough(true)
		}
		if s.f&code != 0 {
			st = st.Foreground(th.code)
		}
		if s.f&(mention|link) != 0 {
			st = st.Foreground(th.link)
		}
		if s.f&link != 0 {
			st = st.Underline(true)
		}
		if s.f&(quote|faint) != 0 {
			st = st.Foreground(th.dim)
			if _, plain := base.GetBackground().(lipgloss.NoColor); !plain {
				st = st.Foreground(th.quiet)
			}
		}
		b.WriteString(st.Render(s.text))
	}
	return b.String()
}
