package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"igloo/internal/about"
	"igloo/internal/config"
)

func home(t *testing.T) config.Paths {
	dir := t.TempDir()
	for _, name := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(name, filepath.Join(dir, name))
	}
	paths, err := config.Locate()
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func wantError(t *testing.T, err error, text string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), text) {
		t.Errorf("got %v, want %q", err, text)
	}
}

// Nothing here connects: opening a session doesn't contact Instagram.
func TestLogin(t *testing.T) {
	paths := home(t)
	_, err := open(options{})
	wantError(t, err, "not logged in")

	src := filepath.Join(t.TempDir(), "cookies.json")
	if err = os.WriteFile(src, []byte(`{"sessionid":"SECRETVALUE","csrftoken":"b","ds_user_id":"5"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = run([]string{"import", src}); err != nil {
		t.Fatal(err)
	}
	s, err := open(options{noTyping: true, noReceipts: true})
	if err != nil {
		t.Fatal(err)
	}
	if s.core.TypingEnabled() || s.core.Receipts() {
		t.Error("the switches did nothing")
	}
	_, err = open(options{})
	wantError(t, err, "already running")
	wantError(t, run([]string{"import", src}), "already running")
	s.close()

	if info, _ := os.Stat(paths.State); info.Mode().Perm() != 0o700 {
		t.Errorf("the folder has mode %v", info.Mode())
	}
	entries, _ := os.ReadDir(paths.State)
	for _, e := range entries {
		info, _ := e.Info()
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v", e.Name(), info.Mode())
		}
	}

	if s, err = open(options{}); err != nil {
		t.Fatal("reopening:", err)
	}
	s.close()
}

func TestDemoLeavesTheRealAppAlone(t *testing.T) {
	paths := home(t)
	s, err := open(options{demo: true})
	if err != nil {
		t.Fatal(err)
	}
	settle = 100 * time.Millisecond
	var out strings.Builder
	if err = check(t.Context(), &out, s); err != nil || !strings.Contains(out.String(), "Account recognised: true") {
		t.Errorf("%q, %v", out.String(), err)
	}
	s.close()
	if entries, _ := os.ReadDir(paths.State); len(entries) != 0 {
		t.Errorf("wrote %v", entries)
	}
	if _, err = os.Stat(paths.Config); !os.IsNotExist(err) {
		t.Error("touched the config file")
	}
	if _, err = os.Stat(filepath.Dir(s.mediaDir)); !os.IsNotExist(err) {
		t.Error("left its folder behind")
	}
}

func TestBadArguments(t *testing.T) {
	home(t)
	wantError(t, run([]string{"import"}), "usage")
	wantError(t, run([]string{"improt", "x"}), "improt")
	wantError(t, run([]string{"--demo", "--images", "ascii"}), "images must be")
}

func TestVersion(t *testing.T) {
	var out strings.Builder
	if err := printVersion(&out); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "igloo "+about.Version+"\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if err := run([]string{"--version"}); err != nil {
		t.Error(err)
	}
}
