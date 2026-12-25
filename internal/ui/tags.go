package ui

import (
	"image"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// tag is someone who can be mentioned with an @ in a group.
type tag struct{ name, title string }

// typedTag is what follows the @ that's being typed at the cursor.
func (a *App) typedTag() (string, bool) {
	lines := strings.Split(a.input.Value(), "\n")
	if a.input.Line() >= len(lines) {
		return "", false
	}
	line := []rune(lines[a.input.Line()])
	line = line[:min(len(line), a.input.Column())]
	for i := len(line) - 1; i >= 0; i-- {
		switch {
		case line[i] == '@':
			// Right after a letter it's more likely an email address.
			return string(line[i+1:]), i == 0 || !isWord(line[i-1])
		case line[i] == ' ':
			return "", false
		}
	}
	return "", false
}

// tags lists who to offer. It's nil whenever the list isn't on the screen.
func (a *App) tags() (out []tag) {
	if !a.tagging || a.focus != onInput || !a.chat.Group || a.chat.IsRequest() || a.recorder != nil || a.dialog() != nil || a.lay.convo.Dy() < 3 {
		return nil
	}
	typed, ok := a.typedTag()
	if !ok {
		return nil
	}
	typed = strings.ToLower(typed)
	add := func(name, title string) {
		if name == "" {
			return
		}
		for _, word := range append(strings.Fields(title), name, title) {
			if strings.HasPrefix(strings.ToLower(word), typed) {
				out = append(out, tag{name, title})
				return
			}
		}
	}
	for _, u := range a.chat.Members {
		add(u.Username, u.Name)
	}
	add("everyone", "")
	return out
}

// tagKey handles the keys that belong to the list while it's open.
func (a *App) tagKey(key string, tags []tag) bool {
	switch key {
	case "down":
		a.tagSel = (a.tagSel + 1) % len(tags)
	case "up":
		a.tagSel = (a.tagSel + len(tags) - 1) % len(tags)
	case "enter", "tab":
		a.insertTag(tags[min(a.tagSel, len(tags)-1)])
	case "esc":
		a.tagging = false
	default:
		return false
	}
	return true
}

func (a *App) insertTag(t tag) {
	typed, _ := a.typedTag()
	for range []rune(typed) {
		a.input, _ = a.input.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	line := []rune(strings.Split(a.input.Value(), "\n")[a.input.Line()])
	col := a.input.Column()
	spaced := col < len(line) && line[col] == ' '
	a.input.InsertString(t.name)
	if !spaced {
		a.input.InsertString(" ")
	}
	a.tagging = false
}

// tagArea is where the list goes, just above the message, and its first row.
func (a *App) tagArea() (box image.Rectangle, top int) {
	n := len(a.tags())
	if n == 0 {
		return image.Rectangle{}, 0
	}
	r := a.lay.convo
	rows := min(n, 6, r.Dy()-2)
	w := min(46, r.Dx())
	top = max(0, min(a.tagSel, n-1)-rows+1)
	bottom := a.lay.input.Min.Y
	return image.Rect(r.Min.X, bottom-rows-2, r.Min.X+w, bottom), top
}

func (a *App) drawTags(box image.Rectangle, top int) string {
	th, tags := a.th, a.tags()
	rows, inner := box.Dy()-2, box.Dx()-4
	bar := th.scrollbar(rows, top, rows, len(tags), true)
	lines := make([]string, rows)
	for i := range rows {
		t := tags[top+i]
		title := oneLine(t.title)
		if t.name == "everyone" && t.title == "" {
			title = "the whole group"
		}
		name, room := "@"+oneLine(t.name), inner-2
		nameW := min(width(name), room)
		ns, ts := fg(th.text), fg(th.dim)
		if top+i == min(a.tagSel, len(tags)-1) {
			ns, ts = ns.Background(th.selected).Bold(true), ts.Background(th.selected)
		}
		lines[i] = ns.Render(fit(name, nameW)) + ts.Render(fit("  "+title, room-nameW)) + " " + bar[i]
	}
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(th.accent).Padding(0, 1).Render(strings.Join(lines, "\n"))
}

func (a *App) clickTag(at image.Point) bool {
	box, top := a.tagArea()
	if !at.In(box) {
		return false
	}
	if row := at.Y - box.Min.Y - 1; row >= 0 && row < box.Dy()-2 {
		a.insertTag(a.tags()[top+row])
	}
	return true
}
