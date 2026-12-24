// Package config loads the user's settings and locates the app's files.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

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
	c := Default()
	md, err := toml.DecodeFile(path, &c)
	if errors.Is(err, fs.ErrNotExist) {
		if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return c, err
		}
		return c, os.WriteFile(path, []byte(defaultFile), 0o600)
	} else if err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if extra := md.Undecoded(); len(extra) > 0 {
		return c, fmt.Errorf("%s: unknown option %q", path, extra[0].String())
	}
	if err = c.Validate(); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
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
