package media

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"igloo/internal/backend"
	"igloo/internal/model"
)

var (
	ErrNoPicture   = errors.New("there's no picture in the clipboard")
	ErrNoClipboard = errors.New("install wl-clipboard or xclip to paste pictures")
)

// clipboardTypes are the formats Instagram takes, best first.
var clipboardTypes = []string{"image/png", "image/jpeg", "image/webp", "image/gif"}

// readClipboard returns one type of the clipboard's contents, or the list of types if kind is empty.
func readClipboard(ctx context.Context, kind string) ([]byte, error) {
	var cmd *exec.Cmd
	if _, err := exec.LookPath("wl-paste"); err == nil && os.Getenv("WAYLAND_DISPLAY") != "" {
		args := []string{"--list-types"}
		if kind != "" {
			args = []string{"--no-newline", "--type", kind}
		}
		cmd = exec.CommandContext(ctx, "wl-paste", args...)
	} else if _, err = exec.LookPath("xclip"); err == nil {
		if kind == "" {
			kind = "TARGETS"
		}
		cmd = exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-o", "-t", kind)
	} else {
		return nil, ErrNoClipboard
	}
	cmd.WaitDelay = time.Second
	return cmd.Output()
}

// Clipboard gets a copied picture ready to send. It's ErrNoPicture if the
// clipboard is better pasted as text. Whoever calls this deletes the file, whose
// path follows file:// in the attachment's URL.
func (l *Library) Clipboard(ctx context.Context) (backend.Media, model.Attachment, error) {
	fail := func(err error) (backend.Media, model.Attachment, error) {
		return backend.Media{}, model.Attachment{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	list, err := readClipboard(ctx, "")
	if errors.Is(err, ErrNoClipboard) {
		return fail(err)
	} else if err != nil {
		return fail(ErrNoPicture) // the tools fail when it's empty
	}
	types := strings.Fields(string(list))
	i := slices.IndexFunc(clipboardTypes, func(t string) bool { return slices.Contains(types, t) })
	if i < 0 {
		return fail(ErrNoPicture)
	}
	// Spreadsheets copy cells as text and as a picture of them; the text is
	// meant then. Browsers may add just a picture's address.
	for _, t := range []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain"} {
		if !slices.Contains(types, t) {
			continue
		}
		text, err := readClipboard(ctx, t)
		if s := strings.TrimSpace(string(text)); err == nil && s != "" && (len(strings.Fields(s)) > 1 || !strings.Contains(s, ":/")) {
			return fail(ErrNoPicture)
		}
		break
	}
	data, err := readClipboard(ctx, clipboardTypes[i])
	if err != nil || len(data) == 0 {
		return fail(errors.New("couldn't read the picture from the clipboard"))
	}
	ext := extensions[clipboardTypes[i]]
	f, err := os.CreateTemp(l.dir, "pasted-*"+ext)
	if err != nil {
		return fail(err)
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err == nil {
		_, err = Decode(data, maxSide)
	}
	var m backend.Media
	var att model.Attachment
	if err == nil {
		m, att, err = Prepare(ctx, f.Name())
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return fail(err)
	}
	m.Name, att.Name = "picture"+ext, "picture"+ext
	return m, att, nil
}
