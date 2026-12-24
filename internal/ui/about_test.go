package ui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"igloo/internal/about"
)

func TestIglooArt(t *testing.T) {
	first := iglooArt(0)
	moved, recoloured := false, false
	for frame := range 200 {
		art := iglooArt(frame)
		if len(art) != len(first) {
			t.Fatalf("frame %d has %d rows, not %d", frame, len(art), len(first))
		}
		for y, l := range art {
			plain := ansi.Strip(l)
			if width(l) != iglooW {
				t.Fatalf("frame %d, row %d is %d wide", frame, y, width(l))
			}
			if strings.ContainsFunc(plain, func(r rune) bool { return r < ' ' || r > '~' }) {
				t.Fatalf("not ASCII: %q", plain)
			}
			moved = moved || plain != ansi.Strip(first[y])
			recoloured = recoloured || (plain == ansi.Strip(first[y]) && l != first[y])
		}
	}
	if !moved || !recoloured {
		t.Errorf("snow moved: %t, colours changed: %t", moved, recoloured)
	}
}

func TestAbout(t *testing.T) {
	r := start(t, 100, 40)
	has := func(want bool, texts ...string) {
		t.Helper()
		for _, s := range texts {
			if strings.Contains(r.screen(), s) != want {
				t.Fatalf("%q on screen should be %t\n%s", s, want, r.screen())
			}
		}
	}
	const roof = `_.-"""""-._`
	r.keys("A")
	has(true, "About igloo", about.Version, "AGPL-3.0-or-later", "Open source components", roof)
	has(false, "charm.land/bubbletea")

	r.keys("tab")
	has(true, "charm.land/bubbletea", "MIT", roof)
	r.keys("j", "j", "enter") // a component does nothing
	has(true, "charm.land/bubbletea")
	d := r.a.dialog()
	r.send(tea.MouseClickMsg{X: d.x + 4, Y: d.listY + 3, Button: tea.MouseLeft})
	has(true, "charm.land/bubbletea")
	r.keys("G")
	has(true, "Unicode")
	r.keys("tab")
	has(false, "charm.land/bubbletea")

	r.keys("enter")
	has(true, "charm.land/bubbletea")
	r.keys("enter")
	has(false, "charm.land/bubbletea")
	d = r.a.dialog()
	r.send(tea.MouseClickMsg{X: d.x + 4, Y: d.listY, Button: tea.MouseLeft})
	has(true, "charm.land/bubbletea")

	r.keys("esc")
	if r.a.dialog() != nil {
		t.Fatal("Esc left a dialog open")
	}
}

func TestAboutAnimates(t *testing.T) {
	r := start(t, 100, 40)
	r.keys("A")
	before := r.a.View().Content
	r.until("the igloo to move", func() bool { return r.a.View().Content != before })
	r.keys("esc")
	r.until("the animation to stop", func() bool { return !r.a.ticking })
	time.Sleep(3 * artFrame)
	if r.a.ticking {
		t.Error("still animating after closing")
	}
}

func TestAboutEverySize(t *testing.T) {
	r := start(t, 100, 40)
	r.keys("A")
	for _, open := range []bool{false, true} {
		if open {
			r.keys("tab")
		}
		for _, w := range []int{30, 45, 60, 80, 100} {
			for h := 10; h <= 40; h++ {
				r.send(tea.WindowSizeMsg{Width: w, Height: h})
				if d := r.a.dialog(); d.h > h || d.listH < 1 {
					t.Fatalf("%dx%d, open %t: %d rows, list of %d\n%s", w, h, open, d.h, d.listH, r.screen())
				}
			}
		}
		r.send(tea.WindowSizeMsg{Width: 80, Height: 24})
		if shown := strings.Contains(r.screen(), `"""""`); shown == open {
			t.Errorf("80x24, open %t: igloo shown: %t\n%s", open, shown, r.screen())
		}
		if open && r.a.dialog().listH < 6 {
			t.Errorf("only %d components fit at 80x24", r.a.dialog().listH)
		}
	}
}

func TestAboutKeyWhileWriting(t *testing.T) {
	r := start(t, 100, 40)
	r.open(r.a.chats[0].ID)
	r.keys("A")
	if r.a.dialog() != nil || r.a.input.Value() != "A" {
		t.Errorf("dialog open: %t, typed %q", r.a.dialog() != nil, r.a.input.Value())
	}
}
