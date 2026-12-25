package media

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"igloo/internal/model"
)

// fakeClipboard puts files named after their type, with _ for /, behind a pretend xclip.
func fakeClipboard(t *testing.T, contents map[string]string) {
	t.Helper()
	bin, dir := t.TempDir(), t.TempDir()
	for kind, data := range contents {
		if err := os.WriteFile(filepath.Join(dir, strings.ReplaceAll(kind, "/", "_")), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script := "#!/bin/sh\ncd '" + dir + "' || exit 1\nif [ \"$5\" = TARGETS ]; then ls | tr _ /; else cat \"$(echo \"$5\" | tr / _)\"; fi\n"
	if err := os.WriteFile(filepath.Join(bin, "xclip"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("WAYLAND_DISPLAY", "")
}

func TestClipboard(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 40, 30))); err != nil {
		t.Fatal(err)
	}
	pic := buf.String()
	for name, c := range map[string]struct {
		contents map[string]string
		want     error
	}{
		"picture":          {map[string]string{"image/png": pic, "text/html": "<img>"}, nil},
		"with its address": {map[string]string{"image/png": pic, "text/plain": "https://example.com/a.png"}, nil},
		"spreadsheet":      {map[string]string{"image/png": pic, "text/plain": "1\t2"}, ErrNoPicture},
		"one cell":         {map[string]string{"image/png": pic, "text/plain": "42"}, ErrNoPicture},
		"text":             {map[string]string{"text/plain": "hello"}, ErrNoPicture},
		"empty":            {nil, ErrNoPicture},
	} {
		t.Run(name, func(t *testing.T) {
			fakeClipboard(t, c.contents)
			l, err := New(t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			m, att, err := l.Clipboard(context.Background())
			if !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
			if err == nil && (string(m.Data) != pic || m.MIME != "image/png" || att.Kind != model.KindImage || att.Width != 40 || att.Height != 30) {
				t.Errorf("got %s, %+v", m.MIME, att)
			}
		})
	}
	t.Run("broken", func(t *testing.T) {
		fakeClipboard(t, map[string]string{"image/png": pic[:40]})
		dir := t.TempDir()
		l, _ := New(dir, nil)
		if _, _, err := l.Clipboard(context.Background()); err == nil {
			t.Error("took a broken picture")
		}
		if left, _ := os.ReadDir(dir); len(left) > 0 {
			t.Error("left a file behind")
		}
	})
	t.Run("no tool", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		l, _ := New(t.TempDir(), nil)
		if _, _, err := l.Clipboard(context.Background()); !errors.Is(err, ErrNoClipboard) {
			t.Errorf("got %v", err)
		}
	})
}
