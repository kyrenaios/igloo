package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSet(t *testing.T) {
	for name, c := range map[string]struct{ before, after string }{
		"keeps the rest": {
			"# mine\nimages = \"blocks\"\n  bell=false # ding\ntyping = false\n",
			"# mine\nimages = \"blocks\"\n  bell=true # ding\ntyping = false\n"},
		"windows":          {"bell = false\r\ntyping = true\r\n", "bell = true\r\ntyping = true\r\n"},
		"already on":       {"bell = true", "bell = true"},
		"adds it":          {"typing = false", "typing = false\n\n# Ring the terminal bell for new messages, with or without notifications.\nbell = true\n"},
		"commented out":    {"# bell = false\n", "# bell = false\n\n# Ring the terminal bell for new messages, with or without notifications.\nbell = true\n"},
		"unusual spelling": {"\"bell\" = false\n", ""},
		"already broken":   {"bell = false\nnonsense = 1\n", ""},
	} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte(c.before), 0o640); err != nil {
			t.Fatal(err)
		}
		err := Set(path, "bell", true)
		want := c.after
		if want == "" {
			want = c.before
			if err == nil {
				t.Errorf("%s: no error", name)
			}
		} else if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got, _ := os.ReadFile(path); string(got) != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o640 {
			t.Errorf("%s: mode is now %v", name, info.Mode())
		}
	}
}

func TestSetThroughLink(t *testing.T) {
	dir := t.TempDir()
	real, link := filepath.Join(dir, "real.toml"), filepath.Join(dir, "config.toml")
	if err := os.WriteFile(real, []byte(defaultFile), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := Set(link, "notifications", false); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Lstat(link); info.Mode()&os.ModeSymlink == 0 {
		t.Error("replaced the link")
	}
	if got, _ := os.ReadFile(real); string(got) != strings.Replace(defaultFile, "\nnotifications = true", "\nnotifications = false", 1) {
		t.Errorf("got %s", got)
	}
}

func TestSetWithoutFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "igloo", "config.toml")
	if err := Set(path, "typing", false); err != nil {
		t.Fatal(err)
	}
	want := Default()
	want.Typing = false
	if got, err := Load(path); err != nil || got != want {
		t.Errorf("got %+v, %v", got, err)
	}
}
