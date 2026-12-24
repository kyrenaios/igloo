package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"igloo/internal/backend"
	"igloo/internal/model"
)

// ffmpeg converts a file and returns the result.
func ffmpeg(ctx context.Context, in, ext string, args ...string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "igloo-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "out"+ext)
	full := append([]string{"-nostdin", "-v", "error", "-y", "-i", in}, args...)
	msg, err := exec.CommandContext(ctx, "ffmpeg", append(full, out)...).CombinedOutput()
	if errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("this needs ffmpeg")
	} else if err != nil {
		first, _, _ := strings.Cut(strings.TrimSpace(string(msg)), "\n")
		return nil, fmt.Errorf("ffmpeg couldn't convert this: %s", first)
	}
	return os.ReadFile(out)
}

const (
	pcmRate   = 8000
	waveBars  = 100
	voiceName = "voice.m4a"
)

func prepareVoice(ctx context.Context, path string) (backend.Media, model.Attachment, error) {
	data, err := ffmpeg(ctx, path, ".m4a", "-vn", "-c:a", "aac", "-b:a", "64k", "-ac", "1", "-ar", "44100")
	if err != nil {
		return backend.Media{}, model.Attachment{}, err
	}
	pcm, err := ffmpeg(ctx, path, ".raw", "-vn", "-f", "s16le", "-ac", "1", "-ar", fmt.Sprint(pcmRate))
	if err != nil {
		return backend.Media{}, model.Attachment{}, err
	}
	ms := len(pcm) / 2 * 1000 / pcmRate
	if ms < 500 {
		return backend.Media{}, model.Attachment{}, errors.New("that recording is too short")
	}
	return backend.Media{Name: voiceName, MIME: "audio/mp4", Data: data, Voice: true, DurationMS: ms, Waveform: waveform(pcm, waveBars)},
		model.Attachment{Kind: model.KindVoice, URL: "file://" + path, DurationMS: ms}, nil
}

// waveform reduces 16-bit samples to n loudness values between 0 and 1.
func waveform(pcm []byte, n int) []float64 {
	samples := len(pcm) / 2
	n = min(n, samples)
	out := make([]float64, n)
	loudest := 0.0
	for i := range n {
		from, to := i*samples/n, (i+1)*samples/n
		sum := 0.0
		for j := from; j < to; j++ {
			v := float64(int16(uint16(pcm[2*j])|uint16(pcm[2*j+1])<<8)) / 32768
			sum += v * v
		}
		out[i] = math.Sqrt(sum / float64(to-from))
		loudest = max(loudest, out[i])
	}
	if loudest > 0 {
		for i := range out {
			out[i] /= loudest
		}
	}
	return out
}

// Recorder captures the default microphone until stopped.
type Recorder struct {
	Started time.Time
	cmd     *exec.Cmd
	path    string
	errOut  bytes.Buffer
}

func (l *Library) Record() (*Recorder, error) {
	r := &Recorder{Started: time.Now(), path: filepath.Join(l.dir, fmt.Sprintf("recording-%d.wav", time.Now().UnixNano()))}
	r.cmd = exec.Command("ffmpeg", "-v", "error", "-y", "-f", "pulse", "-i", "default", "-ac", "1", "-t", "300", r.path)
	r.cmd.Stderr = &r.errOut
	r.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Pdeathsig: syscall.SIGTERM}
	if err := r.cmd.Start(); err != nil {
		return nil, fmt.Errorf("couldn't record: %w", err)
	}
	return r, nil
}

func (r *Recorder) stop() {
	_ = r.cmd.Process.Signal(syscall.SIGINT) // lets ffmpeg finish the file
	done := make(chan struct{})
	go func() { _ = r.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		_ = r.cmd.Process.Kill()
		<-done
	}
}

func (r *Recorder) Cancel() {
	r.stop()
	_ = os.Remove(r.path)
}

func (r *Recorder) Finish(ctx context.Context) (backend.Media, model.Attachment, error) {
	r.stop()
	if _, err := os.Stat(r.path); err != nil {
		first, _, _ := strings.Cut(strings.TrimSpace(r.errOut.String()), "\n")
		return backend.Media{}, model.Attachment{}, fmt.Errorf("nothing was recorded: %s", first)
	}
	return prepareVoice(ctx, r.path)
}
