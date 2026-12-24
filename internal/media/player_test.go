package media

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"igloo/internal/demo"
)

func TestPlayer(t *testing.T) {
	if _, err := exec.LookPath("mpv"); err != nil {
		t.Skip("no mpv")
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "mpv.conf"), []byte("ao=null\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MPV_HOME", home)
	l, err := New(t.TempDir(), demo.New().FetchMedia)
	if err != nil {
		t.Fatal(err)
	}
	p, err := l.Play(t.Context(), "demo:///voice-1?seed=1&ms=2000", "mpv")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Stop)
	for end := time.Now().Add(3 * time.Second); p.Position() == 0; time.Sleep(10 * time.Millisecond) {
		if !p.Active() || time.Now().After(end) {
			t.Fatalf("never started: %v", p.cmd.ProcessState)
		}
	}
	p.Toggle()
	time.Sleep(200 * time.Millisecond)
	at := p.Position()
	time.Sleep(200 * time.Millisecond)
	if now := p.Position(); now > at+60*time.Millisecond || // mpv settles slightly
		!p.Active() || !p.Paused() {
		t.Errorf("didn't pause: %s then %s, active %v", at, now, p.Active())
	}
	p.Toggle()
	select {
	case <-p.done:
	case <-time.After(4 * time.Second):
		t.Error("didn't finish")
	}
	levels, err := l.Levels(t.Context(), "demo:///voice-1?seed=1&ms=2000")
	if err != nil || len(levels) != 25 {
		t.Errorf("%d levels, %v", len(levels), err)
	}
}
