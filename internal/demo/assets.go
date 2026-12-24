package demo

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color/palette"
	"image/draw"
	"image/gif"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"igloo/internal/backend"
	"igloo/internal/model"
)

const voiceRate = 16000

// voice makes a WAV file with a little melody.
func voice(seed, ms int) []byte {
	n := voiceRate * ms / 1000
	pcm := make([]int16, n)
	notes := []float64{262, 330, 392, 440, 392, 330, 294, 349}
	for i := range pcm {
		t := float64(i) / voiceRate
		beat := math.Mod(t, .4) / .4
		f := notes[(int(t/.4)*(seed%3+1)+seed)%len(notes)]
		pcm[i] = int16(9000 * math.Exp(-3*beat) * math.Sin(2*math.Pi*f*t))
	}
	var out bytes.Buffer
	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(36+2*n))
	out.WriteString("WAVEfmt ")
	_ = binary.Write(&out, binary.LittleEndian, struct {
		Size       uint32
		Format, Ch uint16
		Rate, Bps  uint32
		Align, Bit uint16
	}{16, 1, 1, voiceRate, voiceRate * 2, 2, 16})
	out.WriteString("data")
	_ = binary.Write(&out, binary.LittleEndian, uint32(2*n))
	_ = binary.Write(&out, binary.LittleEndian, pcm)
	return out.Bytes()
}

// animation makes a GIF of a bouncing face.
func animation(seed, size int) ([]byte, error) {
	face := paint(seed, size/2, size/2, true)
	anim := &gif.GIF{}
	const frames = 16
	for i := range frames {
		img := image.NewPaletted(image.Rect(0, 0, size, size), palette.Plan9)
		draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
		y := size/2 - int(float64(size/2)*math.Abs(math.Sin(math.Pi*float64(i)/frames)))
		draw.Draw(img, image.Rect(size/4, y, size*3/4, y+size/2), face, image.Point{}, draw.Over)
		anim.Image = append(anim.Image, img)
		anim.Delay = append(anim.Delay, 5)
	}
	var out bytes.Buffer
	err := gif.EncodeAll(&out, anim)
	return out.Bytes(), err
}

// video makes a short clip with sound.
func video() ([]byte, error) {
	dir, err := os.MkdirTemp("", "igloo-demo-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "clip.mp4")
	err = exec.Command("ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "mandelbrot=size=640x360:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=330:beep_factor=2", "-t", "8", "-c:v", "libx264", "-preset", "veryfast",
		"-pix_fmt", "yuv420p", "-c:a", "aac", path).Run()
	if err != nil {
		return nil, errors.New("making the demo video needs ffmpeg")
	}
	return os.ReadFile(path)
}

func animated(seed int) model.Attachment {
	u := fmt.Sprintf("demo:///anim-%d?seed=%d&w=320&h=320", seed, seed)
	return model.Attachment{Kind: model.KindGIF, URL: u, PreviewURL: u, Width: 320, Height: 320, Name: "bouncing"}
}

// visitors has people write to you while the demo runs.
func (b *Backend) visitors() {
	type visit struct {
		wait  time.Duration
		chat  string
		from  int64
		text  string
		media []model.Attachment
	}
	visits := []visit{
		{15 * time.Second, "202", 5, "Who's bringing the big camera?", nil},
		{25 * time.Second, "101", 2, "Look who's still up here", []model.Attachment{picture(14, 900, 900)}},
		{25 * time.Second, "103", 5, "", []model.Attachment{animated(3)}},
		{30 * time.Second, "104", 6, "Tests are green on my side (this chat is muted, so no notification)", nil},
		{30 * time.Second, "101", 2, "", []model.Attachment{{Kind: model.KindVoice, URL: "demo:///voice-5?seed=5&ms=6000", DurationMS: 6000}}},
		{30 * time.Second, "105", 7, "", []model.Attachment{{Kind: model.KindSticker, URL: "demo:///sticker-9?seed=9&w=240&h=240", Width: 240, Height: 240, Name: "happy face"}}},
	}
	for i := 0; ; i++ {
		v := visits[i%len(visits)]
		b.mu.Lock()
		c := b.chats[v.chat].Clone()
		b.mu.Unlock()
		who, _ := c.Member(v.from)
		if !b.wait(v.wait) {
			return
		}
		b.events <- backend.Typing{LongChatID: c.LongID, UserIGID: who.IGID, On: true}
		if !b.wait(3 * time.Second) {
			return
		}
		b.events <- backend.MessageAdded{Message: b.receive(c.ID, who, v.text, v.media)}
	}
}

func (b *Backend) wait(d time.Duration) bool {
	select {
	case <-time.After(d):
		return true
	case <-b.ctx.Done():
		return false
	}
}
