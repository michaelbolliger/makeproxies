package main

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

var (
	normal   = tcell.StyleDefault
	accent   = normal.Foreground(tcell.ColorDarkCyan).Bold(true)
	success  = normal.Foreground(tcell.ColorMediumSeaGreen).Bold(true)
	muted    = normal.Foreground(tcell.ColorGray)
	chip     = normal.Background(tcell.ColorDarkCyan).Foreground(tcell.ColorWhite).Bold(true)
	selected = normal.Background(tcell.ColorTeal).Foreground(tcell.ColorWhite).Bold(true)
	warning  = normal.Foreground(tcell.ColorOrange)
)

func (u *ui) pageSize() int {
	_, height := u.screen.Size()
	return max(1, height-6)
}

func (u *ui) text(x, y int, text string, style tcell.Style) {
	width, _ := u.screen.Size()
	for _, r := range text {
		if unicode.IsControl(r) {
			r = ' '
		}
		size := runewidth.RuneWidth(r)
		if x+size > width-1 {
			break
		}
		if size > 0 {
			u.screen.SetContent(x, y, r, nil, style)
			x += size
		}
	}
}

func (u *ui) header(title string) {
	width, _ := u.screen.Size()
	u.text(2, 0, "▶  Makeproxies", accent)
	u.text(width-len(version)-2, 0, version, muted)
	u.text(2, 1, strings.Repeat("─", max(0, width-4)), muted)
	u.text(2, 2, title, normal.Bold(true))
}

func (u *ui) footer(detail, keys string) {
	_, height := u.screen.Size()
	if u.notice != "" {
		u.text(2, height-2, u.notice, warning)
	} else {
		u.text(2, height-2, detail, normal)
	}
	u.text(2, height-1, keys, accent)
}

func (u *ui) row(index int, active bool, text string) {
	width, _ := u.screen.Size()
	style := normal
	prefix := "  "
	if active {
		style = selected
		prefix = "› "
		u.text(1, index+3, strings.Repeat(" ", width-2), style)
	}
	u.text(1, index+3, prefix+text, style)
}

func (u *ui) draw() {
	u.screen.Clear()
	u.screen.HideCursor()
	width, height := u.screen.Size()
	switch {
	case width < 38 || height < 9:
		u.text(0, 0, "Resize terminal to at least 38 × 9", warning)
	case u.confirmClear:
		u.header("Clear all default Makeproxies logs?")
		u.footer("Custom log folders are excluded.", "y Clear logs   Esc Cancel")
	case u.job != nil:
		u.drawJob(width - 4)
	case u.edit != nil:
		edit := u.edit
		u.header(edit.title)
		left := runewidth.TruncateLeft(string(edit.text[:edit.cursor]), max(0, runewidth.StringWidth(string(edit.text[:edit.cursor]))-width+8), "")
		u.text(2, 4, "> "+left+string(edit.text[edit.cursor:]), normal)
		u.screen.ShowCursor(4+runewidth.StringWidth(left), 4)
		hint := "Leave empty to clear the suffix."
		if u.focus == jobsField {
			hint = "Enter auto or 1–16."
		}
		if u.picker != nil {
			hint = tail(u.picker.dir, width-4)
		}
		if edit.drop {
			hint = "Select one MP4, MXF, MOV or folder."
			if u.focus == outputField {
				hint = "Select one existing output folder."
			}
		}
		u.footer(hint, "Enter Save   Ctrl+U Clear   Esc Back")
	case u.picker != nil:
		b := u.picker
		u.header(fmt.Sprintf("%s   %d/%d", u.settings()[u.focus].label, b.cursor+1, len(b.items)))
		first := max(0, min(len(b.items)-u.pageSize(), b.cursor-u.pageSize()/2))
		for i, name := range b.items[first:min(len(b.items), first+u.pageSize())] {
			symbol := "▷ "
			switch {
			case first+i == 0:
				symbol = "✓ "
			case name == "../":
				symbol = "↑ "
			case strings.HasSuffix(name, "/"):
				symbol = "▸ "
			case u.focus == cubeField:
				symbol = "◇ "
			}
			u.row(i, first+i == b.cursor, symbol+runewidth.Truncate(name, width-7, "…"))
		}
		keys := "Enter Select   ← Parent   g Path   ~ Home   Esc Back"
		if u.focus == outputField {
			keys = "Enter Select   Drop folder   ← Parent   n New   g Path   ~ Home   Esc Back"
		} else if u.focus == sourceField {
			keys = "Enter Select   Drop clip or folder   ← Parent   g Path   ~ Home   Esc Back"
		}
		if u.focus == logField {
			keys = "Enter Select  ← Parent  n New  g Path  a Automatic  Esc Back"
		}
		u.footer(tail(b.dir, width-4), keys)
	default:
		u.drawSettings(width, height)
	}
	u.screen.Show()
}

func tail(value string, width int) string {
	if runewidth.StringWidth(value) <= width {
		return value
	}
	return runewidth.TruncateLeft(value, runewidth.StringWidth(value)-width+1, "…")
}

func (u *ui) drawSettings(width, height int) {
	u.header("")
	rows := u.settings()
	grouped := height >= 26
	first := max(0, min(len(rows)-u.pageSize(), int(u.focus)-u.pageSize()/2))
	y := 3
	if grouped {
		y = 2
	}
	for i := first; i < len(rows) && y < height-2; i++ {
		f := field(i)
		row := rows[i]
		if grouped {
			switch f {
			case sourceField:
				u.text(2, y, "FILES", muted)
				y++
			case codecField:
				if height >= 30 {
					y++
				}
				w, h := u.opts.dimensions()
				u.text(2, y, fmt.Sprintf("VIDEO   ·   %d × %d", w, h), muted)
				y++
			case overlayField:
				if height >= 30 {
					y++
				}
				u.text(2, y, "OPTIONS", muted)
				y++
			case jobsField:
				if height >= 30 {
					y++
				}
				u.text(2, y, "BATCH", muted)
				y++
			case runField:
				if height >= 30 {
					y++
				}
			}
		}
		active := f == u.focus
		style := normal
		if active {
			style = accent
			u.text(1, y, "›", accent)
		}
		if f == runField {
			action := chip
			if active {
				action = success.Reverse(true)
			}
			u.text(3, y, "  ▶  Start batch   r  ", action)
			break
		}
		u.text(3, y, string(row.key), muted)
		u.text(6, y, row.label, style)
		choices := []string{}
		switch f {
		case codecField:
			choices = []string{"hevc", "h264"}
		case sizeField:
			choices = []string{"720p", "1080p"}
		case xocnField:
			choices = []string{"off", "resolve", "s03"}
		case modeField:
			choices = modes()
		case existingField:
			choices = []string{"skip", "rename", "overwrite"}
		}
		x := 22
		if len(choices) > 0 && width >= 58 {
			for _, option := range choices {
				color := muted
				if option == row.value {
					color = chip
				}
				u.text(x, y, " "+choiceLabel(option)+" ", color)
				x += len(choiceLabel(option)) + 4
			}
		} else {
			value := row.value
			color := normal
			switch {
			case len(choices) > 0:
				value = choiceLabel(value)
			case f == sourceField || f == outputField || f == cubeField || f == logField:
				value = "▸ " + tail(value, width-x-6)
			case strings.HasPrefix(value, "●"):
				color = success
			case strings.HasPrefix(value, "○"):
				color = muted
			}
			if active {
				color = selected
			}
			u.text(x, y, " "+tail(value, width-x-4)+" ", color)
		}
		y++
	}
	hint := ""
	switch u.focus {
	case sourceField:
		hint = "Drop a clip or folder, then Enter"
	case outputField:
		hint = "Drop an output folder, then Enter"
	case sizeField:
		hint = "Use a separate output or suffix to keep both sizes"
	case xocnField:
		hint = "Resolve Studio for RAW · S03 for camera proxy"
	case jobsField:
		hint = "← / → Adjust   Enter auto or 1–16"
	case modeField:
		if u.opts.mode == "hardware" {
			hint = "VideoToolbox only · Clean frames"
		}
	case overlayField:
		hint = "Clip name + timecode"
	case lutField, cubeField:
		hint = "Sony S-Log3 → s709"
	case existingField:
		if u.opts.overwrite == "overwrite" {
			hint = "Replace existing proxies"
		}
	}
	u.footer(hint, "↑↓ Move   Enter Edit   r Run   q Quit")
}

func choiceLabel(value string) string {
	switch value {
	case "resolve":
		return "Resolve"
	case "s03":
		return "S03"
	case "hardware":
		return "VideoToolbox"
	case "h264":
		return "H.264"
	case "hevc", "cpu":
		return strings.ToUpper(value)
	}
	return value
}
