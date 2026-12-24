// Package config loads the user's settings and locates the app's files.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
)

type Config struct {
	Images        string `toml:"images"`
	ReadReceipts  bool   `toml:"read_receipts"`
	Typing        bool   `toml:"typing"`
	Notifications bool   `toml:"notifications"`
	HideContents  bool   `toml:"hide_notification_contents"`
	Bell          bool   `toml:"bell"`
	VideoPlayer   string `toml:"video_player"`
	ImageViewer   string `toml:"image_viewer"`
	HourlyCap     int    `toml:"hourly_request_cap"`
	RequestGapMS  int    `toml:"request_gap_ms"`
}

const defaultFile = `# How to draw pictures: "kitty" (kitty graphics) or "blocks" (coloured blocks).
images = "kitty"

# Tell people when you've read their messages.
read_receipts = true

# Send and show "typing…". Uses two extra connections to Instagram.
typing = true

# Desktop notifications for new messages.
notifications = true

# Leave the sender and the message out of desktop notifications.
hide_notification_contents = false

# Ring the terminal bell for new messages, with or without notifications.
bell = false

# Programs for opening media. An empty image viewer means the system default.
video_player = "mpv"
image_viewer = ""

# Account protection: the most requests sent to Instagram in any hour, and
# the shortest pause between two requests.
hourly_request_cap = 150
request_gap_ms = 900
`

func Default() Config {
	var c Config
	if _, err := toml.Decode(defaultFile, &c); err != nil {
		panic(err)
	}
	return c
}

func (c Config) Validate() error {
	if c.Images != "kitty" && c.Images != "blocks" {
		return fmt.Errorf(`images must be "kitty" or "blocks", not %q`, c.Images)
	}
	if c.HourlyCap < 10 || c.HourlyCap > 1000 {
		return fmt.Errorf("hourly_request_cap must be between 10 and 1000, not %d", c.HourlyCap)
	}
	if c.RequestGapMS < 250 {
		return fmt.Errorf("request_gap_ms must be at least 250, not %d", c.RequestGapMS)
	}
	return nil
}

// Load reads the config file, creating it with the defaults if it's missing.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return Default(), err
		}
		return Default(), os.WriteFile(path, []byte(defaultFile), 0o600)
	} else if err != nil {
		return Default(), err
	}
	c, err := parse(string(data))
	if err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func parse(text string) (Config, error) {
	c := Default()
	md, err := toml.Decode(text, &c)
	if err != nil {
		return c, err
	}
	if extra := md.Undecoded(); len(extra) > 0 {
		return c, fmt.Errorf("unknown option %q", extra[0].String())
	}
	return c, c.Validate()
}

// Set changes one on/off option in the config file and leaves the rest of the
// file, comments included, as it is.
func Set(path, option string, on bool) error {
	if _, err := Load(path); err != nil { // also creates a missing file
		return err
	}
	path, err := filepath.EvalSymlinks(path) // keep a link to a dotfiles folder
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	before := string(data)
	after := setLine(before, option, on)
	// Make sure that changed this option and nothing else.
	want, err := parse(before)
	if err != nil {
		return err
	}
	if _, err = toml.Decode(fmt.Sprintf("%s = %t", option, on), &want); err != nil {
		return err
	}
	if got, err := parse(after); err != nil || got != want {
		return fmt.Errorf("couldn't find where to change %s in %s", option, path)
	}
	if after == before {
		return nil
	}
	return replace(path, []byte(after))
}

func setLine(text, option string, on bool) string {
	line := regexp.MustCompile(`(?m)^([ \t]*` + regexp.QuoteMeta(option) + `[ \t]*=[ \t]*)(?:true|false)\b`)
	value := fmt.Sprintf("${1}%t", on)
	if line.MatchString(text) {
		return line.ReplaceAllString(text, value)
	}
	// The file is from before this option existed: add it with its explanation.
	for _, part := range strings.Split(defaultFile, "\n\n") {
		if line.MatchString(part) {
			return strings.TrimRight(text, "\n") + "\n\n" + strings.TrimRight(line.ReplaceAllString(part, value), "\n") + "\n"
		}
	}
	return text
}

// replace swaps in a file's new contents all at once, keeping its mode.
func replace(path string, data []byte) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Chmod(info.Mode().Perm()), f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

type Paths struct{ Config, State, Cache string }

func xdg(env, fallback string) string {
	if dir := os.Getenv(env); filepath.IsAbs(dir) {
		return filepath.Join(dir, "igloo")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, fallback, "igloo")
}

// Locate returns the app's directories, creating the private ones.
func Locate() (Paths, error) {
	p := Paths{
		Config: filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "config.toml"),
		State:  xdg("XDG_STATE_HOME", ".local/state"),
		Cache:  xdg("XDG_CACHE_HOME", ".cache"),
	}
	for _, dir := range []string{p.State, p.Cache} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return p, err
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return p, err
		}
	}
	return p, nil
}
