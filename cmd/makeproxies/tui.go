package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
)

type field int

const (
	sourceField field = iota
	recursiveField
	outputField
	codecField
	sizeField
	xocnField
	modeField
	existingField
	overlayField
	lutField
	cubeField
	dateField
	suffixField
	jobsField
	logField
	verboseField
	clearField
	runField
)

type setting struct {
	key          rune
	label, value string
}

type ui struct {
	screen       tcell.Screen
	opts         options
	focus        field
	notice       string
	picker       *browser
	edit         *editor
	job          *jobView
	exitCode     int
	confirmClear bool
	discardDrop  bool
}

func menu(ctx context.Context, o options, stderr io.Writer) int {
	screen, err := tcell.NewScreen()
	if err == nil {
		err = screen.Init()
	}
	if err != nil {
		fmt.Fprintln(stderr, "Cannot open interactive terminal:", err)
		return 1
	}
	defer screen.Fini()
	screen.EnablePaste()
	u := ui{screen: screen, opts: o}
	return u.loop(ctx)
}

func (u *ui) loop(ctx context.Context) int {
	events := make(chan tcell.Event)
	quit := make(chan struct{})
	defer close(quit)
	go u.screen.ChannelEvents(events, quit)
	var paste []rune
	u.draw()
	for {
		var updates <-chan jobEvent
		if u.job != nil {
			updates = u.job.events
		}
		select {
		case <-ctx.Done():
			u.stop()
			return 130
		case msg := <-updates:
			u.updateJob(msg)
		case event := <-events:
			switch e := event.(type) {
			case *tcell.EventResize:
				u.screen.Sync()
			case *tcell.EventPaste:
				if e.Start() {
					paste = []rune{}
					continue
				}
				u.paste(paste)
				paste = nil
			case *tcell.EventKey:
				if paste != nil {
					switch e.Key() {
					case tcell.KeyRune:
						paste = append(paste, e.Rune())
					case tcell.KeyEnter, tcell.KeyCtrlJ:
						paste = append(paste, '\n')
					}
					continue
				}
				if !u.handle(ctx, e) {
					return u.exitCode
				}
			case nil, *tcell.EventError:
				u.stop()
				return 1
			}
		}
		u.draw()
	}
}

func (u *ui) paste(text []rune) {
	if u.job != nil || u.confirmClear || u.discardDrop {
		return
	}
	trimmed := strings.TrimSpace(string(text))
	if u.edit == nil {
		if !looksLikePath(trimmed) {
			return
		}
		if !u.dropTarget() {
			u.notice = "Highlight Source or Output first."
			return
		}
		u.startDrop()
	}
	u.notice = ""
	if u.dropTarget() && strings.Contains(trimmed, "\n") {
		u.notice = "Drop one path at a time."
		return
	}
	u.edit.insert(slices.DeleteFunc(text, func(r rune) bool { return r == '\n' })...)
}

func (u *ui) source() string {
	if u.opts.root != "" {
		return u.opts.root
	}
	if u.opts.input != "" {
		return u.opts.input
	}
	return "input"
}

func toggle(on bool) string {
	if on {
		return "● On"
	}
	return "○ Off"
}

func (u *ui) settings() []setting {
	o := u.opts
	cube, suffix := o.lutFile, o.suffix
	if cube == "" {
		cube = "Automatic"
	}
	if suffix == "" {
		suffix = "—"
	}
	overlays := toggle(!o.noOverlays)
	if o.mode == "hardware" {
		overlays = "○ Off · locked"
	}
	jobs := strconv.Itoa(o.jobs)
	if o.jobs == 0 {
		jobs = "Auto"
	}
	logDir := o.logDir
	if logDir == "" {
		logDir = "Automatic"
	}
	return []setting{
		{'1', "Source", u.source()},
		{'2', "Subfolders", toggle(o.root != "")},
		{'3', "Output", o.output},
		{'4', "Codec", o.codec},
		{'s', "Resolution", o.size},
		{'x', "Sony X-OCN", o.xocn},
		{'5', "Pipeline", o.mode},
		{'6', "Existing files", o.overwrite},
		{'7', "Overlays", overlays},
		{'8', "Sony LUT", toggle(!o.noLUT)},
		{'l', "LUT file", cube},
		{'9', "Date folders", toggle(o.sort)},
		{'0', "Suffix", suffix},
		{'j', "Parallel jobs", jobs},
		{'g', "Log folder", logDir},
		{'v', "Verbose log", toggle(o.verbose)},
		{'c', "Clear logs", "Default logs only"},
		{'r', "Start batch", ""},
	}
}

func modes() []string {
	if runtime.GOOS == "darwin" {
		return []string{"auto", "hardware", "cpu"}
	}
	return []string{"auto", "cpu"}
}

func (u *ui) handle(ctx context.Context, e *tcell.EventKey) bool {
	if u.discardDrop && e.Key() == tcell.KeyRune {
		return true
	}
	u.notice = ""
	if u.discardDrop {
		u.discardDrop = false
		if e.Key() == tcell.KeyEnter || e.Key() == tcell.KeyEsc {
			return true
		}
	}
	if u.job != nil {
		return u.jobKey(e)
	}
	if e.Key() == tcell.KeyCtrlC {
		u.exitCode = 130
		return false
	}
	// Some terminals send Finder drops as ordinary keys without paste markers.
	// Catch absolute paths, quotes and file:// before they trigger shortcuts.
	if u.edit == nil && e.Key() == tcell.KeyRune && strings.ContainsRune("/'\"f", e.Rune()) {
		if !u.dropTarget() || u.confirmClear {
			u.discardDrop = true
			u.notice = "Esc to dismiss. Drop on Source or Output."
			return true
		}
		u.startDrop()
	}
	if u.confirmClear {
		u.confirmClear = false
		if e.Rune() == 'y' {
			if err := clearDefaultLogs(); err != nil {
				u.notice = err.Error()
			} else {
				u.notice = "Cleared default logs"
			}
		}
		return true
	}
	if u.edit != nil {
		u.editKey(e)
		return true
	}
	if u.picker != nil {
		u.browseKey(e)
		return true
	}
	rows := u.settings()
	direction := 1
	switch e.Key() {
	case tcell.KeyEsc:
		return false
	case tcell.KeyRune:
		if e.Rune() == 'q' {
			return false
		}
		if e.Rune() != ' ' {
			index := slices.IndexFunc(rows, func(s setting) bool { return s.key == e.Rune() })
			if index < 0 {
				return true
			}
			u.focus = field(index)
		}
	case tcell.KeyLeft, tcell.KeyRight:
		if u.focus == jobsField {
			if e.Key() == tcell.KeyLeft {
				u.opts.jobs = max(0, u.opts.jobs-1)
			} else if u.opts.jobs < maxJobs {
				u.opts.jobs++
			}
			return true
		}
		if u.focus == sourceField || u.focus == outputField || u.focus == cubeField || u.focus >= suffixField {
			return true
		}
		if e.Key() == tcell.KeyLeft {
			direction = -1
		}
	case tcell.KeyEnter:
	default:
		u.focus = field(move(e.Key(), int(u.focus), len(rows), u.pageSize()))
		return true
	}
	u.activate(ctx, direction)
	return true
}

func move(key tcell.Key, index, count, page int) int {
	switch key {
	case tcell.KeyUp, tcell.KeyBacktab:
		index--
	case tcell.KeyDown, tcell.KeyTab:
		index++
	case tcell.KeyHome:
		index = 0
	case tcell.KeyEnd:
		index = count - 1
	case tcell.KeyPgUp:
		index -= page
	case tcell.KeyPgDn:
		index += page
	}
	return max(0, min(index, count-1))
}

func cycle(current string, direction int, choices ...string) string {
	index := slices.Index(choices, current)
	if index < 0 {
		return choices[0]
	}
	return choices[(index+len(choices)+direction)%len(choices)]
}

func (u *ui) activate(ctx context.Context, direction int) {
	o := &u.opts
	switch u.focus {
	case sourceField, outputField, cubeField, logField:
		u.openBrowser()
	case recursiveField:
		if o.root != "" {
			o.input, o.root = o.root, ""
		} else if info, err := os.Stat(u.source()); err == nil && !info.IsDir() {
			u.notice = "Choose a source folder to include subfolders."
		} else {
			o.root, o.input = u.source(), ""
		}
	case codecField:
		o.codec = cycle(o.codec, direction, "h264", "hevc")
	case sizeField:
		o.size = cycle(o.size, direction, "720p", "1080p")
	case xocnField:
		o.xocn = cycle(o.xocn, direction, "off", "resolve", "s03")
	case modeField:
		o.mode = cycle(o.mode, direction, modes()...)
	case existingField:
		o.overwrite = cycle(o.overwrite, direction, "skip", "rename", "overwrite")
	case overlayField:
		if o.mode == "hardware" {
			u.notice = "Choose auto or cpu to enable text overlays."
		} else {
			o.noOverlays = !o.noOverlays
		}
	case lutField:
		o.noLUT = !o.noLUT
	case dateField:
		o.sort = !o.sort
	case suffixField:
		u.startEdit("Filename suffix", o.suffix)
	case jobsField:
		u.startEdit("Parallel jobs", "")
	case verboseField:
		o.verbose = !o.verbose
	case clearField:
		u.confirmClear = true
	case runField:
		u.startJob(ctx)
	}
}

type editor struct {
	title  string
	text   []rune
	cursor int
	drop   bool
}

func (u *ui) startEdit(title, value string) {
	text := []rune(value)
	u.edit = &editor{title: title, text: text, cursor: len(text)}
}

func (edit *editor) insert(text ...rune) {
	edit.text = slices.Insert(edit.text, edit.cursor, text...)
	edit.cursor += len(text)
}

func (u *ui) editKey(e *tcell.EventKey) {
	edit := u.edit
	switch e.Key() {
	case tcell.KeyEsc:
		u.edit = nil
	case tcell.KeyCtrlU:
		edit.text, edit.cursor = nil, 0
	case tcell.KeyLeft:
		edit.cursor = max(0, edit.cursor-1)
	case tcell.KeyRight:
		edit.cursor = min(len(edit.text), edit.cursor+1)
	case tcell.KeyHome:
		edit.cursor = 0
	case tcell.KeyEnd:
		edit.cursor = len(edit.text)
	case tcell.KeyDelete:
		if edit.cursor < len(edit.text) {
			edit.text = slices.Delete(edit.text, edit.cursor, edit.cursor+1)
		}
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		if edit.cursor > 0 {
			edit.text = slices.Delete(edit.text, edit.cursor-1, edit.cursor)
			edit.cursor--
		}
	case tcell.KeyRune:
		edit.insert(e.Rune())
	case tcell.KeyEnter:
		value := string(edit.text)
		if u.focus == jobsField {
			n, err := parseJobs(value)
			if err != nil {
				u.notice = err.Error()
				return
			}
			u.opts.jobs = n
		} else if u.focus == suffixField {
			if strings.ContainsAny(value, "/\\:") {
				u.notice = "Use a filename suffix without path separators or colons."
				return
			}
			u.opts.suffix = value
		} else if !u.enterPath(value, edit.drop) {
			return
		}
		u.edit = nil
	}
}
