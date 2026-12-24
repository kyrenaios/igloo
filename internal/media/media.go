// Package media caches, decodes, opens and prepares pictures, videos and recordings.
package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"igloo/internal/backend"
	"igloo/internal/model"
)

const (
	maxSide   = 1200             // stored size of inline pictures
	maxPixels = 50 * 1000 * 1000 // refuse to decode anything bigger
	cacheMax  = 500 << 20
)

type Fetcher func(ctx context.Context, url string) ([]byte, error)

type Library struct {
	dir   string
	fetch Fetcher
	slots chan struct{}
}

func New(dir string, fetch Fetcher) (*Library, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	l := &Library{dir: dir, fetch: fetch, slots: make(chan struct{}, 3)}
	go l.trim()
	return l, nil
}

// path names a cache file. Links are signed and change between visits, so only
// the stable part counts.
func (l *Library) path(raw string) string {
	key := raw
	if u, err := url.Parse(raw); err == nil && u.Path != "" {
		key = u.Path
		if asset := u.Query().Get("asset_id"); asset != "" {
			key += asset
		}
	}
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(l.dir, hex.EncodeToString(sum[:16]))
}

// trim deletes the least recently used files once the cache is too large.
func (l *Library) trim() {
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return
	}
	var files []os.FileInfo
	var total int64
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			files = append(files, info)
			total += info.Size()
		}
	}
	slices.SortFunc(files, func(a, b os.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	for _, f := range files {
		if total <= cacheMax {
			return
		}
		if os.Remove(filepath.Join(l.dir, f.Name())) == nil {
			total -= f.Size()
		}
	}
}

func (l *Library) Bytes(ctx context.Context, raw string) ([]byte, error) {
	if raw == "" {
		return nil, errors.New("there's nothing to open")
	}
	if name, ok := strings.CutPrefix(raw, "file://"); ok {
		return os.ReadFile(name)
	}
	path := l.path(raw)
	if data, err := os.ReadFile(path); err == nil {
		now := time.Now()
		_ = os.Chtimes(path, now, now)
		return data, nil
	}
	select {
	case l.slots <- struct{}{}:
		defer func() { <-l.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	data, err := l.fetch(ctx, raw)
	if err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(l.dir, ".tmp-*")
	if err != nil {
		return data, nil // the cache is only an optimisation
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil && closeErr == nil {
		_ = os.Rename(tmp.Name(), path)
	}
	return data, nil
}

// Picture loads an image, scaled down to a size that suits a terminal.
func (l *Library) Picture(ctx context.Context, raw string) (image.Image, error) {
	data, err := l.Bytes(ctx, raw)
	if err != nil {
		return nil, err
	}
	return Decode(data, maxSide)
}

func Decode(data []byte, limit int) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("can't show this picture format")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxPixels {
		return nil, errors.New("this picture is too large")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("can't show this picture")
	}
	w, h := cfg.Width, cfg.Height
	if big := max(w, h); big > limit {
		w, h = max(1, w*limit/big), max(1, h*limit/big)
		small := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.ApproxBiLinear.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
		return small, nil
	}
	return img, nil
}

var extensions = map[string]string{
	"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif", "image/webp": ".webp",
	"video/mp4": ".mp4", "video/webm": ".webm", "audio/mpeg": ".mp3", "application/pdf": ".pdf",
}

// Save writes the media to a directory under a readable name.
func (l *Library) Save(ctx context.Context, raw, dir, base string) (string, error) {
	data, err := l.Bytes(ctx, raw)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	ext := extensions[http.DetectContentType(data)]
	for i := 0; ; i++ {
		name := base
		if i > 0 {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		path := filepath.Join(dir, name+ext)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		} else if err != nil {
			return "", err
		}
		_, err = f.Write(data)
		return path, errors.Join(err, f.Close())
	}
}

// Open shows the media in an external program. Only names from this app reach
// the command line, never text from a message.
func (l *Library) Open(ctx context.Context, raw, program string, args ...string) error {
	data, err := l.Bytes(ctx, raw)
	if err != nil {
		return err
	}
	dir := filepath.Join(l.dir, "open")
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, filepath.Base(l.path(raw))+extensions[http.DetectContentType(data)])
	if err = os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	return Launch(program, append(args, path)...)
}

// Launch starts a program that keeps running on its own.
func Launch(program string, args ...string) error {
	if program == "" {
		program = "xdg-open"
	}
	cmd := exec.Command(program, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("couldn't start %s: %w", program, err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func expand(path string) string {
	path = strings.TrimSpace(path)
	if len(path) > 1 && (path[0] == '\'' || path[0] == '"') && path[len(path)-1] == path[0] {
		path = path[1 : len(path)-1] // as pasted by file managers
	}
	path = strings.TrimPrefix(path, "file://")
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		home, _ := os.UserHomeDir()
		path = filepath.Join(home, rest)
	}
	return path
}

func readFile(path string) (string, []byte, error) {
	path = expand(path)
	info, err := os.Stat(path)
	if err != nil {
		return "", nil, err
	}
	if !info.Mode().IsRegular() {
		return "", nil, errors.New("that's not a file")
	}
	if info.Size() > 2000<<20 {
		return "", nil, errors.New("that file is too large")
	}
	data, err := os.ReadFile(path)
	return path, data, err
}

// Prepare reads a file to send, converting formats Instagram doesn't take.
func Prepare(ctx context.Context, path string) (backend.Media, model.Attachment, error) {
	var none model.Attachment
	path, data, err := readFile(path)
	if err != nil {
		return backend.Media{}, none, err
	}
	m := backend.Media{Name: filepath.Base(path), MIME: http.DetectContentType(data), Data: data}
	att := model.Attachment{URL: "file://" + path, Name: m.Name}
	kind, _, _ := strings.Cut(m.MIME, "/")
	switch {
	case kind == "image":
		att.Kind = model.KindImage
		if m.MIME == "image/gif" {
			att.Kind = model.KindGIF
			att.PreviewURL = att.URL
		} else if !slices.Contains([]string{"image/jpeg", "image/png", "image/webp"}, m.MIME) {
			return m, none, fmt.Errorf("Instagram doesn't take %s pictures", strings.TrimPrefix(m.MIME, "image/"))
		}
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
			att.Width, att.Height = cfg.Width, cfg.Height
		}
	case kind == "video" || slices.Contains([]string{".mov", ".mkv", ".m4v", ".avi"}, strings.ToLower(filepath.Ext(path))):
		att.Kind = model.KindVideo
		if m.MIME != "video/mp4" {
			if m.Data, err = ffmpeg(ctx, path, ".mp4", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-movflags", "+faststart"); err != nil {
				return m, none, err
			}
			m.MIME, m.Name = "video/mp4", strings.TrimSuffix(m.Name, filepath.Ext(m.Name))+".mp4"
		}
	case kind == "audio" || m.MIME == "application/ogg":
		return prepareVoice(ctx, path)
	default:
		return m, none, errors.New("only photos, videos and audio can be sent")
	}
	if len(m.Data) > model.MaxFileSize {
		return m, none, errors.New("that's over Instagram's 25 MB limit")
	}
	return m, att, nil
}

// GroupPhoto reads a picture and shrinks it to a sensible JPEG.
func GroupPhoto(path string) ([]byte, error) {
	_, data, err := readFile(path)
	if err != nil {
		return nil, err
	}
	img, err := Decode(data, 1080)
	if err != nil {
		return nil, err
	}
	flat := image.NewRGBA(img.Bounds())
	draw.Draw(flat, flat.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(flat, flat.Bounds(), img, img.Bounds().Min, draw.Over)
	var out bytes.Buffer
	err = jpeg.Encode(&out, flat, &jpeg.Options{Quality: 90})
	return out.Bytes(), err
}
