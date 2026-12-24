package ui

import (
	"hash/fnv"
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
)

type theme struct {
	accent, link, code, dim, faint, text, good, warn, bad color.Color
	mine, theirs, selected, panel                         color.Color
	people                                                []color.Color
}

func newTheme() *theme {
	c := lipgloss.Color
	return &theme{
		accent: c("#f0568c"), link: c("#8cc8ff"), code: c("#ffcf8a"), dim: c("#a3a0b0"), faint: c("#4a4757"), text: c("#ecebf2"),
		good: c("#6fd39a"), warn: c("#f5c065"), bad: c("#ff6f6f"),
		mine: c("#6a2f77"), theirs: c("#2d2b38"), selected: c("#33303f"), panel: c("#1d1b26"),
		people: []color.Color{c("#ff9e7a"), c("#8fd18f"), c("#7fb8ff"), c("#d8a0ff"), c("#ffd166"), c("#6fd6d0"), c("#ff8fb8")},
	}
}

func fg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

func (t *theme) person(name string) color.Color {
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return t.people[int(h.Sum32()%uint32(len(t.people)))]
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
