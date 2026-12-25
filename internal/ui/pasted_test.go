package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"igloo/internal/model"
)

// copyPicture puts a picture behind a pretend xclip.
func copyPicture(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	f, err := os.Create(filepath.Join(bin, "pic.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err = png.Encode(f, image.NewRGBA(image.Rect(0, 0, 320, 200))); err != nil {
		t.Fatal(err)
	}
	f.Close()
	script := "#!/bin/sh\nif [ \"$5\" = TARGETS ]; then echo image/png; else cat '" + f.Name() + "'; fi\n"
	if err = os.WriteFile(filepath.Join(bin, "xclip"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("WAYLAND_DISPLAY", "")
}

func (r *rig) pastePicture() string {
	r.t.Helper()
	r.keys("ctrl+v")
	r.until("the picture", func() bool { return r.a.waitingPic() != nil })
	return r.a.waitingPic().att.URL
}

func (r *rig) previewShown(url string) bool {
	for _, p := range r.a.placed() {
		if p.url == url && p.at.In(r.a.lay.input) && r.a.pics[url] != nil && r.a.pics[url].img != nil {
			return true
		}
	}
	return false
}

func gone(url string) bool {
	_, err := os.Stat(strings.TrimPrefix(url, "file://"))
	return os.IsNotExist(err)
}

func TestPastePicture(t *testing.T) {
	copyPicture(t)
	r := start(t, 120, 40)
	r.open("101")
	url := r.pastePicture()
	r.until("the preview", func() bool { return r.previewShown(url) })
	if !strings.Contains(r.screen(), "Picture · 320×200") || r.called("media") {
		t.Fatalf("no preview, or already sent\n%s", r.screen())
	}
	r.typeText("look")
	before := len(r.a.msgs)
	r.keys("enter")
	r.until("both messages", func() bool { return len(r.a.msgs) == before+2 && r.last().Status == model.StatusSent })
	pic, text := r.a.msgs[before], r.a.msgs[before+1]
	if len(pic.Attachments) != 1 || pic.Attachments[0].Kind != model.KindImage || text.Text != "look" {
		t.Errorf("sent %+v, then %+v", pic, text)
	}
	if r.a.waitingPic() != nil || r.a.input.Value() != "" {
		t.Error("the message box isn't empty")
	}
}

func TestPictureStaysInItsChat(t *testing.T) {
	copyPicture(t)
	r := start(t, 120, 40)
	r.open("101")
	first := r.pastePicture()
	r.open("202")
	if r.a.waitingPic() != nil {
		t.Fatal("the picture leaked into another chat")
	}
	r.open("101")
	if r.a.waitingPic() == nil {
		t.Fatal("the picture is lost")
	}
	r.keys("ctrl+v")
	r.until("the second picture", func() bool { return r.a.waitingPic().att.URL != first })
	if !gone(first) {
		t.Error("the replaced picture's file is still there")
	}
	if d := quitDialog(r.a); d.body == "" {
		t.Error("quitting doesn't warn")
	}
	second := r.a.waitingPic().att.URL
	r.keys("esc")
	if r.a.waitingPic() != nil || r.a.focus != onInput || !gone(second) {
		t.Error("Esc should remove the picture, its file, and nothing else")
	}
	third := r.pastePicture()
	r.a.Close()
	if !gone(third) {
		t.Error("closing left the file")
	}
}

func TestPreviewEverySize(t *testing.T) {
	copyPicture(t)
	r := start(t, 120, 40)
	r.open("101")
	url := r.pastePicture()
	r.until("the preview", func() bool { return r.previewShown(url) })
	r.typeText("words")
	for _, w := range []int{30, 50, 80, 120} {
		for h := 10; h <= 40; h++ {
			r.send(tea.WindowSizeMsg{Width: w, Height: h})
			if s := r.screen(); !strings.Contains(s, "Picture") || !strings.Contains(s, "› words") {
				t.Fatalf("%dx%d: no preview or text\n%s", w, h, s)
			}
			if r.a.lay.convo.Dy() < 1 {
				t.Fatalf("%dx%d: no room for messages", w, h)
			}
		}
	}
}
