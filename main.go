// igloo is a terminal app for Instagram direct messages.
//
// SPDX-License-Identifier: AGPL-3.0-or-later
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"igloo/internal/about"
	"igloo/internal/backend"
	"igloo/internal/config"
	"igloo/internal/core"
	"igloo/internal/demo"
	"igloo/internal/ig"
	"igloo/internal/media"
	"igloo/internal/store"
	"igloo/internal/ui"
)

const usage = `Usage:
  igloo [options]          open the app
  igloo import FILE        log in with cookies from your browser
  igloo check [options]    connect once, say whether it worked, and quit
  igloo --demo             try the app with a pretend account

Options:
`

type options struct {
	demo, noTyping, noReceipts bool
	version                    bool
	images                     string
}

func main() {
	if err := run(os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "igloo:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	command := ""
	if len(args) > 0 && (args[0] == "import" || args[0] == "check") {
		command, args = args[0], args[1:]
	}
	var o options
	flags := flag.NewFlagSet("igloo", flag.ContinueOnError)
	flags.Usage = func() {
		fmt.Fprint(flags.Output(), usage)
		flags.PrintDefaults()
	}
	flags.BoolVar(&o.demo, "demo", false, "use a pretend account; never contacts Instagram")
	flags.BoolVar(&o.noTyping, "no-typing", false, "don't send or show typing, this time")
	flags.BoolVar(&o.noReceipts, "no-receipts", false, "don't send read receipts, this time")
	flags.StringVar(&o.images, "images", "", `draw pictures with "kitty" or "blocks", instead of the config file's choice`)
	flags.BoolVar(&o.version, "version", false, "print the version and quit")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if o.version {
		return printVersion(os.Stdout)
	}
	if command == "import" {
		if flags.NArg() != 1 {
			return errors.New("usage: igloo import FILE")
		}
		return importCookies(flags.Arg(0))
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("don't know what %q means; see igloo --help", flags.Arg(0))
	}
	// Closing the terminal window sends SIGHUP; clean up then too.
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGHUP, syscall.SIGTERM, os.Interrupt)
	defer cancel()
	s, err := open(o)
	if err != nil {
		return err
	}
	defer s.close()
	if command == "check" {
		return check(ctx, os.Stdout, s)
	}
	return s.show(ctx)
}

func printVersion(out io.Writer) error {
	_, err := fmt.Fprintln(out, "igloo", about.Version)
	return err
}

// session is everything a running app needs, for a real or a pretend account.
type session struct {
	cfg      config.Config
	cfgPath  string // empty in the demo
	core     *core.Core
	mediaDir string
	demo     bool
	cleanup  []func()
}

func (s *session) onClose(fn func()) { s.cleanup = append(s.cleanup, fn) }

func (s *session) close() {
	for len(s.cleanup) > 0 {
		last := len(s.cleanup) - 1
		s.cleanup[last]()
		s.cleanup = s.cleanup[:last]
	}
}

func open(o options) (s *session, err error) {
	s = &session{demo: o.demo}
	defer func() {
		if err != nil {
			s.close()
		}
	}()
	var paths config.Paths
	// The demo doesn't read the session, the config file or anything else from the real app.
	if o.demo {
		s.cfg = config.Default()
	} else {
		if paths, err = config.Locate(); err != nil {
			return s, err
		}
		s.cfgPath = paths.Config
		if s.cfg, err = config.Load(paths.Config); err != nil {
			return s, err
		}
	}
	if o.images != "" {
		s.cfg.Images = o.images
	}
	s.cfg.Typing = s.cfg.Typing && !o.noTyping
	s.cfg.ReadReceipts = s.cfg.ReadReceipts && !o.noReceipts
	if err = s.cfg.Validate(); err != nil {
		return s, err
	}
	var be backend.Backend
	var st *store.Store
	if o.demo {
		be, st, err = s.openDemo()
	} else {
		be, st, err = s.openReal(paths)
	}
	if err != nil {
		return s, err
	}
	s.core, err = core.New(core.Options{Backend: be, Store: st, Receipts: s.cfg.ReadReceipts, Typing: s.cfg.Typing})
	return s, err
}

func (s *session) openDemo() (backend.Backend, *store.Store, error) {
	dir, err := os.MkdirTemp("", "igloo-demo-")
	if err != nil {
		return nil, nil, err
	}
	s.onClose(func() { _ = os.RemoveAll(dir) })
	s.mediaDir = filepath.Join(dir, "media")
	st, err := store.Open(":memory:")
	if err != nil {
		return nil, nil, err
	}
	s.onClose(func() { _ = st.Close() })
	return demo.New(), st, nil
}

func (s *session) openReal(paths config.Paths) (backend.Backend, *store.Store, error) {
	unlock, err := lock(paths.State)
	if err != nil {
		return nil, nil, err
	}
	s.onClose(unlock)
	logFile, err := openLog(filepath.Join(paths.State, "igloo.log"))
	if err != nil {
		return nil, nil, err
	}
	s.onClose(func() { _ = logFile.Close() })
	st, err := store.Open(filepath.Join(paths.State, "messages.db"))
	if err != nil {
		return nil, nil, err
	}
	s.onClose(func() { _ = st.Close() })
	s.mediaDir = filepath.Join(paths.Cache, "media")
	be, err := ig.New(ig.Options{
		StateDir: paths.State, MediaDir: s.mediaDir, Store: st, Log: logFile, Typing: s.cfg.Typing,
		Gap: time.Duration(s.cfg.RequestGapMS) * time.Millisecond, HourlyCap: s.cfg.HourlyCap,
	})
	if errors.Is(err, ig.ErrNoSession) {
		return nil, nil, errors.New("not logged in yet. Export your instagram.com cookies as JSON or cookies.txt, then run: igloo import FILE")
	} else if err != nil {
		return nil, nil, err
	}
	s.onClose(be.Close)
	return be, st, nil
}

// show runs the interface until the user quits.
func (s *session) show(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	lib, err := media.New(s.mediaDir, s.core.FetchMedia)
	if err != nil {
		return err
	}
	app := ui.New(ctx, ui.Options{Core: s.core, Media: lib, Config: s.cfg, ConfigPath: s.cfgPath, Demo: s.demo})
	defer app.Close()
	go s.core.Run(ctx)
	protocol := tea.ImageProtocolKitty // chosen outright, because st isn't detected
	if s.cfg.Images == "blocks" {
		protocol = tea.ImageProtocolHalfBlocks
	}
	_, err = tea.NewProgram(app, tea.WithContext(ctx), tea.WithImageProtocol(protocol)).Run()
	if ctx.Err() != nil {
		return nil // the terminal is gone
	}
	return err
}

// settle is how long check stays connected, to see that the connection holds.
var settle = 5 * time.Second

// check connects without showing any names or messages.
func check(ctx context.Context, out io.Writer, s *session) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	before, _ := s.core.RequestStats()
	go s.core.Run(ctx)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	var since time.Time
	for {
		select {
		case <-s.core.Updates():
			continue
		case <-ctx.Done():
			return errors.New("didn't connect in time")
		case <-tick.C:
		}
		st := s.core.Status()
		switch {
		case st.State == backend.StateStopped:
			return fmt.Errorf("stopped: %s", st.Detail)
		case st.State != backend.StateConnected:
			since = time.Time{}
			continue
		case since.IsZero():
			since = time.Now()
		}
		if time.Since(since) < settle {
			continue
		}
		used, limit := s.core.RequestStats()
		fmt.Fprintf(out, "Connected. Account recognised: %t. Chats: %d. Requests: %d now, %d of %d this hour.\n",
			s.core.Self().ID != 0, len(s.core.Chats(false)), used-before, used, limit)
		return nil
	}
}

func importCookies(source string) error {
	paths, err := config.Locate()
	if err != nil {
		return err
	}
	unlock, err := lock(paths.State)
	if err != nil {
		return err
	}
	defer unlock()
	if err = ig.Import(source, paths.State); err != nil {
		return err
	}
	fmt.Println("Cookies imported. If they're for a different account than before,\n" +
		"the next start clears the old account's messages from this computer.")
	return nil
}

// lock makes sure only one copy uses the account at a time.
func lock(stateDir string) (unlock func(), err error) {
	f, err := os.OpenFile(filepath.Join(stateDir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("already running in another window")
		}
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

const maxLog = 5 << 20

func openLog(path string) (*os.File, error) {
	if info, err := os.Stat(path); err == nil && info.Size() > maxLog {
		if err = os.Rename(path, path+".old"); err != nil {
			return nil, err
		}
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}
