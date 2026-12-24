package ui

import (
	"hash/fnv"
	"image/color"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"

	"igloo/internal/model"
)

type theme struct {
	accent, link, code, dim, faint, text, good, warn, bad color.Color
	quiet                                                 color.Color // dim, but readable on bubbles
	selected, panel                                       color.Color
	mine                                                  hue
	people                                                []hue
}

// hue is one person's colour: behind their messages, and for their name.
type hue struct{ bubble, name color.Color }

func newTheme() *theme {
	c := lipgloss.Color
	return &theme{
		accent: c("#f0568c"), link: c("#8cc8ff"), code: c("#ffcf8a"), dim: c("#a3a0b0"), faint: c("#4a4757"), text: c("#ecebf2"),
		good: c("#6fd39a"), warn: c("#f5c065"), bad: c("#ff6f6f"),
		quiet: c("#cbc8d6"), selected: c("#33303f"), panel: c("#1d1b26"),
		mine: hue{c("#6a2f77"), c("#d9a3e6")},
		// TestBubbleColours checks these against the text and against mine.
		// There's no blue: it looks like mine to many colour-blind people.
		people: []hue{
			{c("#7c1c20"), c("#ff9390")}, // red
			{c("#6f3a08"), c("#ffb066")}, // orange
			{c("#4a4400"), c("#e0d050")}, // olive
			{c("#1c5010"), c("#93d982")}, // green
			{c("#0a4d3f"), c("#6fdcc8")}, // teal
			{c("#4d3a34"), c("#dcb6a6")}, // brown
		},
	}
}

func fg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

func (t *theme) initials(name string) color.Color {
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return t.people[int(h.Sum32()%uint32(len(t.people)))].name
}

// scatter turns an ID into a random-looking number that never changes.
func scatter(id int64) uint64 {
	x := uint64(id) + 0x9e3779b97f4a7c15
	x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
	x = (x ^ x>>27) * 0x94d049bb133111eb
	return x ^ x>>31
}

// hues gives everyone in a chat a colour. Nobody shares one until they run out.
func (t *theme) hues(chat model.Chat, msgs []model.Message, self int64) map[int64]hue {
	out := map[int64]hue{self: t.mine}
	used := make([]bool, len(t.people))
	left := len(t.people)
	add := func(id int64) {
		if _, ok := out[id]; ok {
			return
		}
		i := int(scatter(id) % uint64(len(t.people)))
		for left > 0 && used[i] {
			i = (i + 1) % len(t.people)
		}
		if !used[i] {
			used[i] = true
			left--
		}
		out[id] = t.people[i]
	}
	ids := make([]int64, len(chat.Members))
	for i, u := range chat.Members {
		ids[i] = u.ID
	}
	slices.Sort(ids) // the server's order can change
	for _, id := range ids {
		add(id)
	}
	for i := len(msgs) - 1; i >= 0; i-- { // people who left, newest first so that older pages change nothing
		if !msgs[i].System {
			add(msgs[i].SenderID)
		}
	}
	return out
}

// scrollbar draws a track of h rows for a view of `view` rows at `top` in `total`.
func (t *theme) scrollbar(h, top, view, total int, active bool) []string {
	out := make([]string, h)
	pos, size := thumb(h, top, view, total)
	bar := fg(t.dim)
	if active {
		bar = fg(t.accent)
	}
	for i := range out {
		switch {
		case size == 0:
			out[i] = " "
		case i >= pos && i < pos+size:
			out[i] = bar.Render("┃")
		default:
			out[i] = fg(t.faint).Render("│")
		}
	}
	return out
}

// thumb places the scrollbar's handle. Its size is 0 when everything fits.
func thumb(h, top, view, total int) (pos, size int) {
	if total <= view || h <= 0 {
		return 0, 0
	}
	size = min(h, max(2, h*view/total))
	return (h - size) * min(top, total-view) / (total - view), size
}

func rule(w int, t *theme) string { return fg(t.faint).Render(strings.Repeat("─", max(0, w))) }
