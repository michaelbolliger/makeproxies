package main

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"
)

type browser struct {
	dir    string
	items  []string
	cursor int
}

func (u *ui) openBrowser() {
	path := u.source()
	switch u.focus {
	case outputField:
		path = u.opts.output
	case logField:
		path = u.opts.logDir
	case cubeField:
		path = u.opts.lutFile
	}
	dir, err := filepath.Abs(path)
	if err != nil {
		u.notice = err.Error()
		return
	}
	for {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			break
		}
		parent := filepath.Dir(dir)
		if dir == parent {
			dir = "."
			break
		}
		dir = parent
	}
	u.listFolder(dir)
}

func (u *ui) allowedFile(path string) bool {
	switch u.focus {
	case sourceField:
		return supported(path)
	case cubeField:
		return strings.EqualFold(filepath.Ext(path), ".cube")
	}
	return false
}

func (u *ui) listFolder(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		u.notice = err.Error()
		return
	}
	var folders, files []string
	if u.focus != cubeField {
		folders = append(folders, "Use this folder")
	} else {
		folders = append(folders, "Use automatic LUT")
	}
	if filepath.Dir(dir) != dir {
		folders = append(folders, "../")
	}
	for _, entry := range entries {
		name := entry.Name()
		mode := entry.Type()
		if mode&os.ModeSymlink != 0 {
			info, err := os.Stat(filepath.Join(dir, name))
			if err != nil {
				continue
			}
			mode = info.Mode()
		}
		if mode.IsDir() {
			folders = append(folders, name+"/")
		} else if mode.IsRegular() && u.allowedFile(name) {
			files = append(files, name)
		}
	}
	next := &browser{dir: dir, items: append(folders, files...)}
	if u.picker != nil && filepath.Dir(u.picker.dir) == dir {
		next.cursor = max(0, slices.Index(next.items, filepath.Base(u.picker.dir)+"/"))
	}
	u.picker = next
}

func (u *ui) browseKey(e *tcell.EventKey) {
	b := u.picker
	switch e.Key() {
	case tcell.KeyEsc:
		u.picker = nil
	case tcell.KeyLeft, tcell.KeyBackspace, tcell.KeyBackspace2:
		u.listFolder(filepath.Dir(b.dir))
	case tcell.KeyRune:
		switch e.Rune() {
		case 'g':
			u.startEdit("Go to folder or select a path", "")
		case 'a':
			if u.focus == logField {
				u.opts.logDir = ""
				u.picker = nil
			}
		case 'n':
			if u.focus == outputField || u.focus == logField {
				u.startEdit("New folder", "")
			}
		case '~':
			if dir, err := os.UserHomeDir(); err == nil {
				u.listFolder(dir)
			}
		}
	case tcell.KeyEnter, tcell.KeyRight:
		item := b.items[b.cursor]
		switch {
		case b.cursor == 0 && e.Key() == tcell.KeyRight:
			return
		case b.cursor == 0 && u.focus == cubeField:
			u.opts.lutFile, u.opts.noLUT = "", false
			u.picker = nil
		case b.cursor == 0:
			u.choose(b.dir, true)
		case strings.HasSuffix(item, "/"):
			u.listFolder(filepath.Join(b.dir, item))
		case e.Key() == tcell.KeyEnter:
			u.choose(filepath.Join(b.dir, item), false)
		}
	default:
		b.cursor = move(e.Key(), b.cursor, len(b.items), u.pageSize())
	}
}

func (u *ui) dropTarget() bool {
	return u.focus == sourceField || u.focus == outputField
}

func looksLikePath(text string) bool {
	return filepath.IsAbs(text) || strings.HasPrefix(text, "'/") ||
		strings.HasPrefix(text, "\"/") || strings.HasPrefix(text, "file://")
}

func (u *ui) startDrop() {
	u.startEdit(u.settings()[u.focus].label+" path", "")
	u.edit.drop = true
}

var pathEscape = regexp.MustCompile(`\\([[:punct:] ])`)

// Terminals can quote a Finder path, escape shell punctuation, or send a file URL.
// Decode only the path itself, without running a shell or expanding variables.
func terminalPath(value string) (string, error) {
	path := strings.TrimSpace(value)
	// Prefer a literal filename when a backslash or trailing space is part of it.
	if filepath.IsAbs(value) && (value != path || filepath.Separator == '/' && strings.Contains(value, "\\")) {
		if _, err := os.Stat(value); err == nil {
			return value, nil
		}
	}
	if len(path) >= 2 && (path[0] == '\'' || path[0] == '"') && path[len(path)-1] == path[0] {
		if path[0] == '\'' {
			return strings.ReplaceAll(path[1:len(path)-1], "'\\''", "'"), nil
		}
		path = path[1 : len(path)-1]
	}
	if strings.HasPrefix(path, "file://") {
		uri, err := url.Parse(path)
		if err != nil || (uri.Host != "" && uri.Host != "localhost") || uri.User != nil ||
			uri.RawQuery != "" || uri.Fragment != "" || !filepath.IsAbs(uri.Path) {
			return "", errors.New("Drop a local file or folder.")
		}
		return filepath.FromSlash(uri.Path), nil
	}
	if filepath.Separator == '/' {
		path = pathEscape.ReplaceAllString(path, "$1")
	}
	return path, nil
}

func (u *ui) enterPath(value string, drop bool) bool {
	if u.dropTarget() && (drop || looksLikePath(value)) {
		var err error
		value, err = terminalPath(value)
		if err != nil {
			u.notice = err.Error()
			return false
		}
	}
	if drop && !filepath.IsAbs(value) {
		u.notice = "Drop one absolute path or press Esc to cancel."
		return false
	}
	if value == "" {
		u.notice = "Enter a path or press Esc to cancel."
		return false
	}
	path := value
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			u.notice = err.Error()
			return false
		}
		path = filepath.Join(home, strings.TrimPrefix(path, "~"))
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(u.picker.dir, path)
	}
	path = filepath.Clean(path)
	info, err := os.Stat(path)
	switch {
	case drop && errors.Is(err, os.ErrNotExist):
		u.notice = "Path not found. Drop one existing item at a time."
		return false
	case errors.Is(err, os.ErrNotExist) && (u.focus == outputField || u.focus == logField):
		u.choose(path, true)
	case err != nil:
		u.notice = err.Error()
		return false
	case info.IsDir() && drop:
		u.choose(path, true)
	case info.IsDir():
		u.listFolder(path)
		return u.notice == ""
	case info.Mode().IsRegular() && u.allowedFile(path):
		u.choose(path, false)
	case u.focus == outputField:
		u.notice = "Choose a folder for output."
		return false
	default:
		u.notice = "Select a supported file or folder."
		return false
	}
	return true
}

func (u *ui) choose(path string, folder bool) {
	switch u.focus {
	case sourceField:
		if folder && u.opts.root != "" {
			u.opts.root, u.opts.input = path, ""
		} else {
			u.opts.input, u.opts.root = path, ""
		}
	case logField:
		u.opts.logDir = path
	case outputField:
		u.opts.output = path
	case cubeField:
		u.opts.lutFile, u.opts.noLUT = path, false
	}
	u.picker = nil
}
