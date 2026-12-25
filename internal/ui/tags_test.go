package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func (r *rig) tagNames() string {
	var names []string
	for _, t := range r.a.tags() {
		names = append(names, t.name)
	}
	return strings.Join(names, " ")
}

func (r *rig) wantInput(want string) {
	r.t.Helper()
	if got := r.a.input.Value(); got != want {
		r.t.Fatalf("typed %q, want %q", got, want)
	}
}

func TestTagList(t *testing.T) {
	r := start(t, 120, 40)
	r.open("202")
	r.typeText("hi @")
	all := strings.Fields(r.tagNames())
	if len(all) != 4 || all[3] != "everyone" {
		t.Fatalf("lists %v", all)
	}
	for _, name := range all {
		if !strings.Contains(r.screen(), "@"+name) {
			t.Errorf("%s isn't shown\n%s", name, r.screen())
		}
	}
	r.keys("down", "enter")
	r.wantInput("hi @" + all[1] + " ")
	if r.a.tags() != nil || r.called("send") {
		t.Fatal("still listing, or sent")
	}

	r.typeText("and @NOO") // any case
	if got := r.tagNames(); got != "noor.films" {
		t.Fatalf("lists %q", got)
	}
	r.keys("tab")
	r.wantInput("hi @" + all[1] + " and @noor.films ")

	r.typeText("@")
	r.keys("up") // from the first to the last
	r.keys("enter")
	r.wantInput("hi @" + all[1] + " and @noor.films @everyone ")
}

func TestTagListCloses(t *testing.T) {
	r := start(t, 120, 40)
	r.open("202")
	r.typeText("@")
	r.keys("esc")
	if r.a.tags() != nil || r.a.focus != onInput {
		t.Fatal("Esc should only close the list")
	}
	r.keys("backspace")
	r.typeText("me@")
	if r.a.tags() != nil {
		t.Error("listed for an email address")
	}
	r.typeText(" @zzz")
	if r.a.tags() != nil {
		t.Error("listed without a match")
	}
	r.keys("backspace", "backspace", "backspace")
	if r.a.tags() == nil {
		t.Error("not listed after deleting back to @")
	}
	r.keys("space")
	if r.a.tags() != nil {
		t.Error("still listed after a space")
	}
	r.open("101") // not a group
	r.typeText("@")
	if r.a.tags() != nil {
		t.Error("listed outside a group")
	}
}

func TestTagInTheMiddle(t *testing.T) {
	r := start(t, 120, 40)
	r.open("202")
	r.typeText("one")
	r.keys("ctrl+j")
	r.typeText("thanks a lot")
	for range len(" a lot") {
		r.send(tea.KeyPressMsg(tea.Key{Code: tea.KeyLeft}))
	}
	r.typeText(" @noo")
	r.keys("enter")
	r.wantInput("one\nthanks @noor.films a lot")
	r.typeText("!")
	r.wantInput("one\nthanks @noor.films! a lot")
}

func TestTagClick(t *testing.T) {
	r := start(t, 120, 40)
	r.open("202")
	r.typeText("@")
	want := r.a.tags()[2].name
	box, _ := r.a.tagArea()
	r.send(tea.MouseClickMsg{X: box.Min.X + 3, Y: box.Min.Y + 3, Button: tea.MouseLeft})
	r.wantInput("@" + want + " ")
}

func TestTagListEverySize(t *testing.T) {
	r := start(t, 120, 40)
	r.open("202")
	r.typeText("@")
	for _, w := range []int{30, 50, 80, 120} {
		for h := 10; h <= 40; h += 3 {
			r.send(tea.WindowSizeMsg{Width: w, Height: h})
			if len(r.a.tags()) == 0 || !strings.Contains(r.screen(), "@"+r.a.tags()[0].name) {
				t.Fatalf("%dx%d: the first name isn't shown\n%s", w, h, r.screen())
			}
		}
	}
}
