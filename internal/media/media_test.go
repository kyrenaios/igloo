package media

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"igloo/internal/demo"
	"igloo/internal/model"
)

func TestDemoMedia(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	be := demo.New()
	fetches := 0
	l, err := New(t.TempDir(), func(ctx context.Context, u string) ([]byte, error) { fetches++; return be.FetchMedia(ctx, u) })
	if err != nil {
		t.Fatal(err)
	}
	for raw, want := range map[string]struct {
		mime string
		kind model.Kind
	}{
		"demo:///picture-1?seed=1&w=300&h=200": {"image/png", model.KindImage},
		"demo:///anim-1?seed=1&w=120&h=120":    {"image/gif", model.KindGIF},
		"demo:///video":                        {"video/mp4", model.KindVideo},
		"demo:///voice-1?seed=1&ms=2000":       {"audio/mp4", model.KindVoice},
	} {
		path, err := l.Save(t.Context(), raw, t.TempDir(), "x")
		if err != nil {
			t.Fatal(raw, err)
		}
		m, att, err := Prepare(t.Context(), path)
		if err != nil || m.MIME != want.mime || att.Kind != want.kind || len(m.Data) == 0 {
			t.Errorf("%s: %s %s %v", raw, m.MIME, att.Kind, err)
		}
		if want.kind == model.KindVoice && (m.DurationMS != 2000 || len(m.Waveform) != waveBars) {
			t.Errorf("voice: %d ms, %d bars", m.DurationMS, len(m.Waveform))
		}
	}
	n := fetches
	if _, err = l.Picture(t.Context(), "demo:///picture-1?seed=1&w=300&h=200&signature=changed"); err != nil || fetches != n {
		t.Error("not cached", err)
	}
}

func TestPrepareRefuses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.txt")
	_ = os.WriteFile(path, []byte("hello"), 0o600)
	for _, p := range []string{path, "/dev/zero", t.TempDir(), "/nonexistent"} {
		if _, _, err := Prepare(t.Context(), p); err == nil {
			t.Error("accepted " + p)
		}
	}
}
