package media

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Player plays one sound in the background with mpv, controlled over its IPC socket.
type Player struct {
	URL  string
	cmd  *exec.Cmd
	done chan struct{}

	mu     sync.Mutex
	conn   net.Conn
	paused bool
	pos    time.Duration
}

func (l *Library) Play(ctx context.Context, raw, program string) (*Player, error) {
	if !strings.HasPrefix(filepath.Base(program), "mpv") {
		program = "mpv" // the only player whose controls we know
	}
	path, err := l.local(ctx, raw)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "igloo-mpv-")
	if err != nil {
		return nil, err
	}
	socket := filepath.Join(dir, "ipc")
	p := &Player{URL: raw, done: make(chan struct{})}
	p.cmd = exec.Command(program, "--no-video", "--really-quiet", "--no-terminal", "--pause=no", "--loop-file=no", "--keep-open=no", "--idle=no",
		"--input-ipc-server="+socket, "--", path)
	p.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err = p.cmd.Start(); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("couldn't start %s: %w", program, err)
	}
	go func() {
		_ = p.cmd.Wait()
		_ = os.RemoveAll(dir)
		close(p.done)
	}()
	go p.follow(socket)
	return p, nil
}

// follow connects to mpv and keeps track of the position.
func (p *Player) follow(socket string) {
	var conn net.Conn
	for {
		var err error
		if conn, err = net.Dial("unix", socket); err == nil {
			break
		}
		select {
		case <-p.done:
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
	defer conn.Close()
	p.mu.Lock()
	p.conn = conn
	p.command("observe_property", 1, "time-pos")
	if p.paused {
		p.command("set_property", "pause", true)
	}
	p.mu.Unlock()
	lines := bufio.NewScanner(conn)
	for lines.Scan() {
		var ev struct {
			Event string
			Name  string
			Data  any
		}
		if json.Unmarshal(lines.Bytes(), &ev) != nil || ev.Event != "property-change" || ev.Name != "time-pos" {
			continue
		}
		if seconds, ok := ev.Data.(float64); ok {
			p.mu.Lock()
			p.pos = time.Duration(seconds * float64(time.Second))
			p.mu.Unlock()
		}
	}
}

// command needs p.mu.
func (p *Player) command(args ...any) {
	if data, err := json.Marshal(map[string]any{"command": args}); err == nil && p.conn != nil {
		_ = p.conn.SetWriteDeadline(time.Now().Add(time.Second))
		_, _ = p.conn.Write(append(data, '\n'))
	}
}

// Active reports whether the sound is loaded: playing or paused.
func (p *Player) Active() bool {
	if p == nil {
		return false
	}
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

// Toggle pauses or resumes.
func (p *Player) Toggle() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.paused = !p.paused
	p.command("set_property", "pause", p.paused)
}

func (p *Player) Paused() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.paused
}

func (p *Player) Position() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pos
}

func (p *Player) Stop() {
	if p.Active() {
		_ = p.cmd.Process.Kill()
		select { // its temporary folder goes away once it has ended
		case <-p.done:
		case <-time.After(time.Second):
		}
	}
}

// LevelStep is how much sound each value from Levels covers.
const LevelStep = 80 * time.Millisecond

// Levels measures how loud a recording is over time, from 0 to 1.
func (l *Library) Levels(ctx context.Context, raw string) ([]float64, error) {
	path, err := l.local(ctx, raw)
	if err != nil {
		return nil, err
	}
	pcm, err := ffmpeg(ctx, path, ".raw", "-vn", "-t", "600", "-f", "s16le", "-ac", "1", "-ar", fmt.Sprint(pcmRate))
	if err != nil {
		return nil, err
	}
	return waveform(pcm, len(pcm)/2/int(pcmRate*LevelStep/time.Second)), nil
}

// local returns a file with the media, downloading it if needed.
func (l *Library) local(ctx context.Context, raw string) (string, error) {
	if name, ok := strings.CutPrefix(raw, "file://"); ok {
		return name, nil
	}
	if _, err := l.Bytes(ctx, raw); err != nil {
		return "", err
	}
	return l.path(raw), nil
}
