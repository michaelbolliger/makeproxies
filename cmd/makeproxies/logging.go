package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
)

const logName = "makeproxies.log"

func defaultLogs() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "Makeproxies", "logs"), nil
}

func openLog(o options, output string) (*os.File, error) {
	dir := o.logDir
	var err error
	if dir == "" {
		dir, err = defaultLogs()
	} else {
		dir, err = filepath.Abs(dir)
	}
	if err != nil {
		return nil, err
	}
	if o.dry {
		rel, err := filepath.Rel(pathKey(output), pathKey(dir))
		if err == nil && (rel == "." || filepath.IsLocal(rel)) {
			return nil, errors.New("dry-run logs must be outside the output directory")
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("expected a plain log directory: %s", dir)
	}
	if o.logDir == "" {
		if !o.dry {
			if err := cleanLogs(dir, time.Now().Add(-14*24*time.Hour)); err != nil {
				return nil, err
			}
		}
		// Independent launches in the same second must not share a log.
		stamp := time.Now().Format("20060102_150405")
		path := filepath.Join(dir, stamp)
		if err := os.Mkdir(path, 0700); errors.Is(err, os.ErrExist) {
			path, err = os.MkdirTemp(dir, stamp+"_")
			if err != nil {
				return nil, err
			}
		} else if err != nil {
			return nil, err
		}
		dir = path
	}
	path := filepath.Join(dir, logName)
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("expected a regular log file at %s", path)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	entry, check := os.Lstat(path)
	if err != nil || check != nil || !info.Mode().IsRegular() || !os.SameFile(info, entry) {
		f.Close()
		return nil, fmt.Errorf("log path changed: %s", path)
	}
	return f, nil
}

var logFolder = regexp.MustCompile(`^[0-9]{8}_[0-9]{6}(_[0-9]+)?$`)

// Only remove Makeproxies logs.
func cleanLogs(root string, before time.Time) error {
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("expected a log directory at %s", root)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !logFolder.MatchString(entry.Name()) {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		path := filepath.Join(dir, logName)
		file, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !file.Mode().IsRegular() || (!before.IsZero() && !file.ModTime().Before(before)) {
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		_ = os.Remove(dir) // Leave nonempty folders intact.
	}
	return nil
}

func clearDefaultLogs() error {
	dir, err := defaultLogs()
	if err != nil {
		return err
	}
	return cleanLogs(dir, time.Time{})
}

// stdout and stderr can share a buffer. Serialize both along with their
// persistent log entries, including writes from FFmpeg's stderr pipe.
type batchWriter struct {
	mu     *sync.Mutex
	stream io.Writer
	logger *log.Logger
}

func (w batchWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	clean := cleanText(data)
	w.logger.Print(strings.TrimSuffix(clean, "\n"))
	_, err := io.WriteString(w.stream, clean)
	return len(data), err
}

func cleanText(data []byte) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return ' '
		}
		return r
	}, string(data))
}

type safeLog struct{ io.Writer }

func (s safeLog) Write(data []byte) (int, error) {
	_, err := io.WriteString(s.Writer, cleanText(data))
	return len(data), err
}
