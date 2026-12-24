package ui

import (
	"image/color"
	"math"
	"slices"
	"testing"

	"igloo/internal/model"
)

func linear(c color.Color) (out [3]float64) {
	r, g, b, _ := c.RGBA()
	for i, v := range []uint32{r, g, b} {
		x := float64(v) / 0xffff
		if x <= 0.04045 {
			out[i] = x / 12.92
		} else {
			out[i] = math.Pow((x+0.055)/1.055, 2.4)
		}
	}
	return
}

// contrast is the WCAG ratio; 4.5 is the minimum for text and 7 the stricter level.
func contrast(a, b color.Color) float64 {
	lum := func(c color.Color) float64 { l := linear(c); return .2126*l[0] + .7152*l[1] + .0722*l[2] }
	x, y := lum(a), lum(b)
	return (max(x, y) + .05) / (min(x, y) + .05)
}

type vision [3][3]float64

var visions = map[string]vision{ // Machado et al. 2009
	"usual":        {{1, 0, 0}, {0, 1, 0}, {0, 0, 1}},
	"deuteranopia": {{.367322, .860646, -.227968}, {.280085, .672501, .047413}, {-.01182, .04294, .968881}},
	"protanopia":   {{.152286, 1.052583, -.204868}, {.114503, .786281, .099216}, {-.003882, -.048116, 1.051998}},
}

// distance is how different two colours look, in OKLab. Around 0.02 is just noticeable.
func distance(a, b color.Color, v vision) float64 {
	lab := func(c color.Color) [3]float64 {
		l := linear(c)
		mul := func(m vision, x [3]float64) (out [3]float64) {
			for i := range out {
				out[i] = max(0, m[i][0]*x[0]+m[i][1]*x[1]+m[i][2]*x[2])
			}
			return
		}
		l = mul(v, l)
		l = mul(vision{{.4122214708, .5363325363, .0514459929}, {.2119034982, .6806995451, .1073969566}, {.0883024619, .2817188376, .6299787005}}, l)
		x, y, z := math.Cbrt(l[0]), math.Cbrt(l[1]), math.Cbrt(l[2])
		return [3]float64{.2104542553*x + .793617785*y - .0040720468*z, 1.9779984951*x - 2.428592205*y + .4505937099*z, .0259040371*x + .7827717662*y - .808675766*z}
	}
	p, q := lab(a), lab(b)
	return math.Sqrt((p[0]-q[0])*(p[0]-q[0]) + (p[1]-q[1])*(p[1]-q[1]) + (p[2]-q[2])*(p[2]-q[2]))
}

func TestBubbleColours(t *testing.T) {
	th := newTheme()
	for i, h := range append([]hue{th.mine}, th.people...) {
		if c := contrast(h.bubble, th.text); c < 7 {
			t.Errorf("%v: text contrast %.1f", h.bubble, c)
		}
		for name, c := range map[string]color.Color{"quiet": th.quiet, "link": th.link, "code": th.code} {
			if c := contrast(h.bubble, c); c < 4.5 {
				t.Errorf("%v: %s contrast %.1f", h.bubble, name, c)
			}
		}
		if i == 0 {
			continue
		}
		for name, v := range visions {
			if d := distance(h.bubble, th.mine.bubble, v); d < .08 {
				t.Errorf("%v is too close to mine with %s vision: %.3f", h.bubble, name, d)
			}
		}
		for _, other := range th.people[i:] {
			if d := distance(h.bubble, other.bubble, visions["usual"]); d < .06 {
				t.Errorf("%v and %v are too close: %.3f", h.bubble, other.bubble, d)
			}
		}
	}
}

func TestHues(t *testing.T) {
	th := newTheme()
	n := len(th.people)
	chat := model.Chat{}
	for i := range n {
		chat.Members = append(chat.Members, model.User{ID: int64(1000 + i)})
	}
	got := th.hues(chat, nil, 1)
	seen := map[hue]bool{}
	for _, h := range got {
		seen[h] = true
	}
	if len(seen) != n+1 || got[1] != th.mine {
		t.Errorf("%d different colours for %d people", len(seen), n+1)
	}
	slices.Reverse(chat.Members)
	msgs := []model.Message{{SenderID: 7777}, {SenderID: 1}, {SenderID: 1003}} // someone who left
	again := th.hues(chat, msgs, 1)
	for id, h := range got {
		if again[id] != h {
			t.Errorf("%d changed colour", id)
		}
	}
	if again[7777].bubble == nil || again[7777] == th.mine {
		t.Error("someone who left has no colour of their own")
	}
	counts := map[hue]int{}
	for id := range int64(6000) {
		counts[th.hues(model.Chat{Members: []model.User{{ID: id + 10}}}, nil, 1)[id+10]]++
	}
	for h, c := range counts {
		if c < 800 || c > 1200 {
			t.Errorf("%v used %d times out of 6000", h, c)
		}
	}
}
