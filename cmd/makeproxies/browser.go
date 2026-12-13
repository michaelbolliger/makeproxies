package main

import (
	"errors"
	"os"
	"path/filepath"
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

func (u *ui) enterPath(value string) bool {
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
	case errors.Is(err, os.ErrNotExist) && (u.focus == outputField || u.focus == logField):
		u.choose(path, true)
	case err != nil:
		u.notice = err.Error()
		return false
	case info.IsDir():
		u.listFolder(path)
		return u.notice == ""
	case info.Mode().IsRegular() && u.allowedFile(path):
		u.choose(path, false)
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
