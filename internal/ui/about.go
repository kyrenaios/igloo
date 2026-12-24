package ui

import (
	"fmt"
	"image/color"
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"igloo/internal/about"
)

// artFrame is how long each picture of the animation stays.
const artFrame = 120 * time.Millisecond

const (
	iglooW    = 44
	iglooLeft = 8 // where the igloo starts in the bottom row, after the ground
	iglooEnd  = 32
)

// The colons are the light in the doorway. The bottom row continues as the ground.
var iglooShape = []string{
	``,
	`               _.-"""""-._`,
	`            .-'__|____|___'-.`,
	`          .'_|____|____|____|'.`,
	`         /____|____|___.-"""-._\`,
	`        |__|____|____|/ .---. \_|`,
	`        |____|____|__| /:::::\__|`,
	`________|__|____|____|_|:::::|__|___________`,
}

func aboutDialog(open bool, since time.Time) *dialog {
	parts := about.Components()
	d := &dialog{title: "About igloo", width: 72,
		body: "Version " + about.Version + " · Instagram messages in your terminal\n" +
			"© 2026 Philopsos Kyrenaios\n" +
			"License: AGPL-3.0-or-later, with no warranty\n" +
			"Unofficial, and not connected to Instagram or Meta",
		art: func() []string { return iglooArt(int(time.Since(since) / artFrame)) },
	}
	toggle := func(a *App) tea.Cmd { return a.open(aboutDialog(!open, since)) }
	d.tab = func(a *App) tea.Cmd {
		a.closeDialog()
		return toggle(a)
	}
	arrow, verb := "▸", "show"
	if open {
		arrow, verb = "▾", "hide"
	}
	d.footer = "tab " + verb + " components · esc close"
	d.items = []item{{title: fmt.Sprintf("%s Open source components (%d)", arrow, len(parts)), do: toggle}}
	if open {
		for _, c := range parts {
			d.items = append(d.items, item{title: strings.TrimSpace(c.Name + " " + c.ShortVersion()), hint: c.License})
		}
	}
	return d
}

// aurora is a pastel colour that changes smoothly with t and repeats every 1.
// Light dims it, down to 0 for black.
func aurora(t, light float64) color.Color {
	wave := func(shift float64) uint8 {
		return uint8(light * (190 + 65*math.Cos(2*math.Pi*(t+shift))))
	}
	return color.RGBA{wave(0), wave(.6), wave(.25), 255}
}

// iglooArt draws one picture of an igloo in the snow, iglooW wide.
func iglooArt(frame int) []string {
	h := len(iglooShape)
	snow := map[[2]int]int{}
	for i := range 16 {
		n := int(scatter(int64(i)) >> 1)
		speed := 3 + i%3 // frames per row; bigger flakes are nearer and faster
		fall := n/iglooW%h + frame/speed
		sway := int(math.Round(math.Sin(float64(frame)/14 + float64(i))))
		snow[[2]int{(n%iglooW + sway + iglooW) % iglooW, fall % h}] = i % 3
	}
	out := make([]string, h)
	for y, shape := range iglooShape {
		left := len(shape) - len(strings.TrimLeft(shape, " "))
		right := len(shape) - 1
		if y == h-1 {
			left, right = iglooLeft, iglooEnd
		}
		var b strings.Builder
		for x := range iglooW {
			c := " "
			if x < len(shape) {
				c = shape[x : x+1]
			}
			st := lipgloss.NewStyle()
			flake, snowing := snow[[2]int{x, y}]
			t := float64(x)/36 + float64(y)/20 - float64(frame)/90
			switch {
			case c == ":": // firelight
				glow := .8 + .12*math.Sin(float64(frame)*.9+float64(x)) + .08*math.Sin(float64(frame)*.37+float64(y))
				st = st.Foreground(color.RGBA{uint8(255 * glow), uint8(190 * glow), uint8(80 * glow), 255}).
					Background(color.RGBA{uint8(190 * glow), uint8(90 * glow), uint8(20 * glow), 255})
			case x >= left && x <= right:
				st = st.Foreground(aurora(t, 1)).Bold(true)
				if y > 1 && x > left && x < right {
					st = st.Background(aurora(t, .28))
				}
			case snowing && c == " ":
				c = []string{"*", "+", "."}[flake]
				st = st.Foreground([]color.Color{lipgloss.Color("#ffffff"), lipgloss.Color("#c9e4ff"), lipgloss.Color("#8fa9c8")}[flake])
			case c == "_":
				st = st.Foreground(lipgloss.Color("#c9e4ff"))
			}
			b.WriteString(st.Render(c))
		}
		out[y] = b.String()
	}
	return out
}
