package demo

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Every kind of demo media has to play in mpv.
func TestMediaPlays(t *testing.T) {
	if _, err := exec.LookPath("mpv"); err != nil {
		t.Skip("no mpv")
	}
	for _, u := range []string{"demo:///video", "demo:///voice-1?seed=1&ms=2000", "demo:///anim-3?seed=3&w=320&h=320"} {
		t.Run(u, func(t *testing.T) {
			t.Parallel()
			data, err := New().FetchMedia(t.Context(), u)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "media")
			if err = os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command("mpv", "--no-config", "--ao=null", "--vo=null", "--untimed", "--ao-null-untimed", "--loop-file=no", path).CombinedOutput(); err != nil {
				t.Errorf("%v: %s", err, out)
			}
		})
	}
}
