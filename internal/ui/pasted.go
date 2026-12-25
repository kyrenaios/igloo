package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"

	"igloo/internal/backend"
	"igloo/internal/media"
	"igloo/internal/model"
)

// pasted is a picture from the clipboard that waits in the message box.
type pasted struct {
	media backend.Media
	att   model.Attachment
}

// discard deletes the picture's file, for when it isn't sent.
func (p *pasted) discard() {
	if p != nil {
		_ = os.Remove(strings.TrimPrefix(p.att.URL, "file://"))
	}
}

type pastedMsg struct {
	chat string
	pic  *pasted
	err  error
}

// waitingPic is the picture in the message box. Edits are only text, so it's put aside then.
func (a *App) waitingPic() *pasted {
	if a.editing != nil {
		return nil
	}
	return a.pasted[a.current]
}

// pasteClipboard pastes a picture, or text if there's none.
func (a *App) pasteClipboard() tea.Cmd {
	id := a.current
	return func() tea.Msg {
		m, att, err := a.lib.Clipboard(a.ctx)
		return pastedMsg{id, &pasted{m, att}, err}
	}
}

func (a *App) pastedPicture(msg pastedMsg) tea.Cmd {
	switch {
	case errors.Is(msg.err, media.ErrNoPicture):
		if msg.chat != a.current {
			return nil
		}
		return textarea.Paste
	case errors.Is(msg.err, media.ErrNoClipboard):
		return tea.Batch(a.say(capital(msg.err.Error())), textarea.Paste)
	case msg.err != nil:
		return a.say(capital(msg.err.Error()))
	}
	refuse := ""
	if msg.chat == a.current && a.editing != nil {
		refuse = "You can't add a picture to an edit"
	} else if c, ok := a.core.Chat(msg.chat); !ok || c.Draft {
		refuse = "Send a text message first to start this chat"
	}
	if refuse != "" {
		msg.pic.discard()
		return a.say(refuse)
	}
	a.pasted[msg.chat].discard()
	a.pasted[msg.chat] = msg.pic
	return nil
}

func (a *App) removePic() {
	a.pasted[a.current].discard()
	delete(a.pasted, a.current)
}

// sendPic sends the waiting picture, then the text, which Instagram takes as a
// message of its own. The text comes back if the picture fails.
func (a *App) sendPic(p *pasted, text, replyTo string) tea.Cmd {
	id := a.current
	delete(a.pasted, id) // its file stays, to show in the chat
	var failed error
	return tea.Batch(a.say("Sending the picture…"), a.run("", func(ctx context.Context) error {
		if failed = a.core.SendMedia(ctx, id, replyTo, p.media, p.att); failed != nil || text == "" {
			return nil
		}
		_, err := a.core.SendText(ctx, id, text, "")
		return err
	}, func(a *App) tea.Cmd {
		if failed == nil {
			return nil
		}
		switch {
		case text == "":
		case a.current != id:
			a.drafts[id] = strings.TrimSpace(text + "\n" + a.drafts[id])
		case a.editing != nil:
			a.drafts[id] = strings.TrimSpace(text + "\n" + a.drafts[id])
		default:
			a.input.SetValue(strings.TrimSpace(text + "\n" + a.input.Value()))
		}
		return a.say(capital(failed.Error()))
	}))
}

// picPreview says how big the preview is. Without room for a picture it's a line of text.
func (a *App) picPreview(maxW, maxH int) (w, h int) {
	p := a.waitingPic()
	if p == nil {
		return 0, 0
	}
	maxW = min(maxW-24, 40) // the rest is for the words beside it
	if maxH = min(maxH, 7); maxH < 2 || maxW < 4 {
		return 0, 1
	}
	return picSize(p.att.Width, p.att.Height, maxW, maxH, a.cellW, a.cellH)
}

// previewAt is where the picture goes in the message box.
func (a *App) previewAt() image.Rectangle {
	r := a.lay.input
	return image.Rect(r.Min.X+3, r.Min.Y+1, r.Min.X+3+a.lay.picW, r.Min.Y+1+a.lay.picH)
}

func (a *App) drawPreview(w int) []string {
	p, th := a.waitingPic(), a.th
	if p == nil {
		return nil
	}
	words := []string{fg(th.text).Render(fmt.Sprintf("Picture · %d×%d", p.att.Width, p.att.Height)),
		fg(th.dim).Render(size(int64(len(p.media.Data))) + " · esc removes")}
	lines := make([]string, a.lay.picH)
	if len(lines) == 1 {
		words = []string{fg(th.text).Render("▣ Picture") + fg(th.dim).Render(" · esc removes")}
	}
	lead := strings.Repeat(" ", 3+a.lay.picW)
	if a.lay.picW > 0 {
		lead += "  "
	}
	for i := range lines {
		if i < len(words) {
			lines[i] = fit(lead+words[i], w)
		} else {
			lines[i] = fit("", w)
		}
	}
	return lines
}
