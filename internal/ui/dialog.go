package ui

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type item struct {
	title, hint string
	danger      bool
	header      bool // a heading that can't be chosen
	mark        bool
	url         string // picture to preview while it's selected
	value       any
	do          func(*App) tea.Cmd
}

// dialog is a list to choose from, optionally with a text field above it.
type dialog struct {
	title  string
	body   string
	footer string
	items  []item
	sel    int
	top    int
	width  int
	busy   bool

	input    *textinput.Model
	filter   func(*App, string) []item
	submit   func(*App, *dialog, string) tea.Cmd // Enter when set; otherwise the chosen item runs
	toggle   func(*App, *dialog, *item)          // Tab
	preview  bool                                // shows the selected item's picture, so a first click only selects
	searched string
	quit     bool               // the prompt for quitting
	art      func() []string    // moving picture under the title, if there's room
	tab      func(*App) tea.Cmd // Tab, whatever is selected
	finish   func(*App) tea.Cmd // Ctrl+G, for lists where Enter only searches

	// Screen position from the last draw, for the mouse.
	x, y, w, h, listY, listH int
}

func newInput(placeholder, value string, th *theme) *textinput.Model {
	in := textinput.New()
	in.Prompt = "› "
	in.Placeholder = placeholder
	in.SetVirtualCursor(false)
	st := in.Styles()
	st.Focused.Prompt, st.Focused.Text, st.Focused.Placeholder = fg(th.accent), fg(th.text), fg(th.dim)
	in.SetStyles(st)
	in.SetValue(value)
	in.CursorEnd()
	in.Focus()
	return &in
}

func (d *dialog) move(by int) {
	n := len(d.items)
	if n == 0 {
		return
	}
	step := 1
	if by < 0 {
		step = -1
	}
	i := min(max(0, d.sel+by), n-1)
	for i >= 0 && i < n && d.items[i].header {
		i += step
	}
	if i >= 0 && i < n {
		d.sel = i
	}
}

func (d *dialog) setItems(items []item) {
	d.items, d.sel, d.top = items, 0, 0
	if len(items) > 0 && items[0].header {
		d.move(1)
	}
}

func (d *dialog) current() *item {
	if d.sel < 0 || d.sel >= len(d.items) || d.items[d.sel].header {
		return nil
	}
	return &d.items[d.sel]
}

func (a *App) open(d *dialog) tea.Cmd {
	if d.filter != nil {
		d.setItems(d.filter(a, ""))
	}
	a.dialogs = append(a.dialogs, d)
	return nil
}

func (a *App) dialog() *dialog {
	if len(a.dialogs) == 0 {
		return nil
	}
	return a.dialogs[len(a.dialogs)-1]
}

func (a *App) closeDialog() {
	if len(a.dialogs) > 0 {
		a.dialogs = a.dialogs[:len(a.dialogs)-1]
	}
}

func (a *App) choose(d *dialog) tea.Cmd {
	it := d.current()
	if it == nil || it.do == nil {
		return nil
	}
	a.closeDialog()
	return it.do(a)
}

func (a *App) dialogKey(d *dialog, msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	page := max(1, d.listH-1)
	switch key {
	case "esc", "ctrl+c", "ctrl+q":
		if d.quit && key != "esc" { // asked for twice
			return a.quit()
		}
		a.closeDialog()
		return nil
	case "enter":
		if d.submit != nil {
			value := ""
			if d.input != nil {
				value = strings.TrimSpace(d.input.Value())
			}
			return d.submit(a, d, value)
		}
		if len(d.items) == 0 && d.input == nil {
			a.closeDialog()
		}
		return a.choose(d)
	case "ctrl+g":
		if d.finish != nil {
			return d.finish(a)
		}
		return nil
	case "down", "ctrl+n", "ctrl+j":
		d.move(1)
		return nil
	case "up", "ctrl+p", "ctrl+k":
		d.move(-1)
		return nil
	case "pgdown":
		d.move(page)
		return nil
	case "pgup":
		d.move(-page)
		return nil
	case "tab":
		if d.tab != nil {
			return d.tab(a)
		}
		if it := d.current(); d.toggle != nil && it != nil {
			d.toggle(a, d, it)
		}
		return nil
	}
	if d.input == nil {
		switch key {
		case "q", "?":
			a.closeDialog()
		case "j":
			d.move(1)
		case "k":
			d.move(-1)
		case "g", "home":
			d.move(-len(d.items))
		case "G", "end":
			d.move(len(d.items))
		}
		return nil
	}
	return a.dialogInput(d, msg)
}

func (a *App) dialogInput(d *dialog, msg tea.Msg) tea.Cmd {
	if d.input == nil {
		return nil
	}
	before := d.input.Value()
	in, cmd := d.input.Update(msg)
	*d.input = in
	if d.filter != nil && in.Value() != before {
		d.setItems(d.filter(a, in.Value()))
	}
	return cmd
}

// draw renders the dialog and works out where it goes.
func (d *dialog) draw(a *App) (box string, cursor *tea.Cursor, preview *picBox) {
	th := a.th
	inner := d.width
	if inner == 0 {
		inner = 56
	}
	inner = max(10, min(inner, a.w-4))
	var lines []string
	add := func(s string) { lines = append(lines, fit(s, inner)) }
	add(fg(th.accent).Bold(true).Render(d.title))
	if d.art != nil {
		// Borders, title, gaps, footer and a few items have to fit too.
		art := d.art()
		if rest := 9 + len(strings.Split(d.body, "\n")) + min(len(d.items), 8); inner >= width(art[0]) && a.h >= rest+len(art) {
			for _, l := range art {
				add(strings.Repeat(" ", (inner-width(l))/2) + l)
			}
		}
	}
	inputRow := -1
	if d.input != nil {
		add("")
		inputRow = len(lines)
		d.input.SetWidth(inner - 4)
		add(d.input.View())
	}
	if d.body != "" {
		add("")
		room := max(1, a.h-len(lines)-7)
		for _, line := range strings.Split(d.body, "\n") {
			for _, l := range wrap([]span{{line, 0}}, inner) {
				if room--; room >= 0 {
					add(fg(th.text).Render(spanText(l)))
				}
			}
		}
	}
	used := len(lines) + 5 // borders, gap and footer
	previewH := 0
	if d.preview {
		previewH = min(8, max(0, a.h-used-6))
	}
	d.listH = min(len(d.items), max(1, a.h-used-previewH-2))
	d.top = min(max(d.top, d.sel-d.listH+1), d.sel)
	d.top = max(0, min(d.top, len(d.items)-d.listH))
	add("")
	listRow := len(lines)
	bar := th.scrollbar(d.listH, d.top, d.listH, len(d.items), true)
	for i := range d.listH {
		it := d.items[d.top+i]
		w := inner - 2
		if it.header {
			lines = append(lines, fit(fg(th.dim).Render(fit(it.title, w)), inner))
			continue
		}
		st := lipgloss.NewStyle().Foreground(th.text)
		if it.danger {
			st = st.Foreground(th.bad)
		}
		lead := "  "
		if it.mark {
			lead = "✓ "
		}
		hint := oneLine(it.hint)
		hintW := min(width(hint), w/2)
		hs := fg(th.dim)
		if d.top+i == d.sel {
			st, hs = st.Background(th.selected).Bold(true), hs.Background(th.selected)
		}
		title := fit(lead+strings.ReplaceAll(clean(it.title), "\n", " "), w-hintW-1)
		lines = append(lines, st.Render(title+" ")+hs.Render(fit(hint, hintW))+" "+bar[i])
	}
	if len(d.items) == 0 && d.filter != nil {
		add(fg(th.dim).Render("Nothing found"))
	}
	if previewH > 0 {
		if it := d.current(); it != nil && it.url != "" {
			w, h := picSize(1, 1, inner, previewH, a.cellW, a.cellH)
			preview = &picBox{url: it.url, x: 2 + (inner-w)/2, y: len(lines) + 1, w: w, h: h}
		}
		for range previewH {
			add("")
		}
	}
	foot := d.footer
	if d.busy {
		foot = "Working…"
	} else if foot == "" {
		foot = "enter choose · esc close"
	}
	add("")
	add(fg(th.dim).Render(foot))
	box = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(th.accent).Padding(0, 1).Render(strings.Join(lines, "\n"))
	d.w, d.h = lipgloss.Width(box), lipgloss.Height(box)
	d.x, d.y = max(0, (a.w-d.w)/2), max(0, (a.h-d.h)/3)
	d.listY = d.y + 1 + listRow
	if d.input != nil {
		if c := d.input.Cursor(); c != nil {
			c.Position.X += d.x + 2
			c.Position.Y = d.y + 1 + inputRow
			cursor = c
		}
	}
	if preview != nil {
		preview.x += d.x
		preview.y += d.y
	}
	return box, cursor, preview
}
