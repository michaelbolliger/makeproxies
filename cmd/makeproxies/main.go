// Copyright 2026 Michael Bolliger
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const version = "0.3.0-beta"
const defaultCodec = "hevc"
const defaultSize = "720p"
const maxJobs = 16

func parseJobs(s string) (int, error) {
	if s == "auto" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > maxJobs {
		return 0, fmt.Errorf("jobs must be auto or 1–%d", maxJobs)
	}
	return n, nil
}

func (o options) dimensions() (int, int) {
	if o.size == "1080p" {
		return 1920, 1080
	}
	return 1280, 720
}

type options struct {
	threads                                                      int
	size, xocn                                                   string
	jobs                                                         int
	logDir                                                       string
	verbose, clearLogs                                           bool
	input, root, output, codec, mode, overwrite, suffix, lutFile string
	noLUT, noOverlays, dry, sort, cpu, tui, version              bool
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, input io.Reader, out, stderr io.Writer) int {
	o := options{}
	flags := flag.NewFlagSet("makeproxies", flag.ContinueOnError)
	flags.SetOutput(stderr)
	setJobs := func(value string) error {
		n, err := parseJobs(value)
		o.jobs = n
		return err
	}
	flags.Func("jobs", "Maximum parallel conversions (auto or 1–16, default auto)", setJobs)
	flags.Func("j", "Alias for --jobs", setJobs)
	flags.StringVar(&o.logDir, "log-dir", "", "Append to makeproxies.log in this directory")
	flags.BoolVar(&o.verbose, "verbose", false, "Log probe metadata and FFmpeg commands")
	flags.BoolVar(&o.clearLogs, "clear-all-logs", false, "Clear default Makeproxies logs and exit")
	flags.StringVar(&o.input, "input", "", "Clip or directory")
	flags.StringVar(&o.root, "root-input", "", "Search directory recursively")
	flags.StringVar(&o.output, "output", "output", "Output directory")
	flags.StringVar(&o.codec, "codec", defaultCodec, "hevc or h264")
	flags.StringVar(&o.size, "resolution", defaultSize, "Proxy resolution (720p or 1080p)")
	flags.StringVar(&o.xocn, "x-ocn", "off", "Sony X-OCN video source (off, resolve or s03)")
	flags.StringVar(&o.mode, "mode", "auto", "auto, hardware (strict VideoToolbox), or cpu")
	flags.StringVar(&o.overwrite, "overwrite", "skip", "skip, rename, or overwrite")
	flags.StringVar(&o.suffix, "suffix", "", "Append a suffix to proxy filenames")
	flags.StringVar(&o.lutFile, "lut-file", "", "Override the LUT for matching Sony footage")
	flags.BoolVar(&o.noLUT, "no-lut", false, "Disable Sony LUT detection")
	var overlays bool
	flags.BoolVar(&overlays, "overlays", runtime.GOOS != "darwin", "Show clip name and timecode overlays")
	flags.BoolVar(&o.noOverlays, "no-overlays", false, "Disable clip name and timecode overlays")
	flags.BoolVar(&o.dry, "dry-run", false, "Print the planned FFmpeg command")
	flags.BoolVar(&o.dry, "n", false, "Alias for --dry-run")
	flags.BoolVar(&o.cpu, "cpu", false, "Alias for --mode cpu")
	flags.BoolVar(&o.sort, "sort-by-date", false, "Group proxies in YYYY-MM-DD folders by recording date, falling back to modification date")
	flags.BoolVar(&o.tui, "tui", false, "Open the interactive terminal interface")
	flags.BoolVar(&o.version, "version", false, "Print the version")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if o.version {
		fmt.Fprintln(out, version)
		return 0
	}
	if o.size != "720p" && o.size != "1080p" {
		fmt.Fprintln(stderr, "--resolution must be 720p or 1080p")
		return 2
	}
	if o.xocn != "off" && o.xocn != "resolve" && o.xocn != "s03" {
		fmt.Fprintln(stderr, "--x-ocn must be off, resolve or s03")
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "Use --input or --root-input to specify footage.")
		return 2
	}
	if o.clearLogs {
		if o.dry {
			fmt.Fprintln(stderr, "--clear-all-logs cannot be combined with --dry-run")
			return 2
		}
		if err := clearDefaultLogs(); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintln(out, "Cleared default Makeproxies logs")
		return 0
	}
	if o.cpu {
		o.mode = "cpu"
	}
	o.noOverlays = o.noOverlays || !overlays
	if !o.dry && (o.tui || (len(args) == 0 && terminal(input) && terminal(out))) {
		return menu(ctx, o, stderr)
	}
	return convert(ctx, o, out, stderr)
}

func terminal(value any) bool {
	file, ok := value.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func validate(o options) error {
	switch {
	case o.jobs < 0 || o.jobs > maxJobs:
		return errors.New("invalid job limit")
	case o.input != "" && o.root != "":
		return errors.New("choose either --input or --root-input")
	case o.output == "":
		return errors.New("output directory is required")
	case o.codec != "h264" && o.codec != "hevc":
		return errors.New("codec must be h264 or hevc")
	case o.mode != "auto" && o.mode != "hardware" && o.mode != "cpu":
		return errors.New("mode must be auto, hardware, or cpu")
	case o.overwrite != "skip" && o.overwrite != "rename" && o.overwrite != "overwrite":
		return errors.New("overwrite must be skip, rename, or overwrite")
	case strings.ContainsAny(o.suffix, "/\\:"):
		return errors.New("suffix must be part of a filename")
	}
	return nil
}

func supported(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".mxf" || ext == ".mp4" || ext == ".mov"
}

func discover(ctx context.Context, o options, output string) ([]string, error) {
	source := o.root
	if source == "" {
		source = o.input
	}
	if source == "" {
		source = "input"
		if !o.dry {
			if err := os.MkdirAll(source, 0755); err != nil {
				return nil, err
			}
		} else if _, err := os.Stat(source); errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
	}
	source, err := filepath.Abs(source)
	if err != nil {
		return nil, err
	}
	source, err = filepath.EvalSymlinks(source)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(source)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		if o.root != "" || !info.Mode().IsRegular() || !supported(source) {
			return nil, fmt.Errorf("unsupported input %s", source)
		}
		return []string{source}, nil
	}
	var files []string
	err = filepath.WalkDir(source, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if entry.IsDir() && path != source && (strings.HasPrefix(entry.Name(), ".makeproxies-") || o.root == "" || pathKey(path) == pathKey(output)) {
			return filepath.SkipDir
		}
		if entry.Type().IsRegular() && supported(path) {
			files = append(files, path)
		}
		return nil
	})
	return files, err
}

func pathKey(path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		parent := filepath.Dir(path)
		if parent != path {
			return strings.ToLower(filepath.Join(pathKey(parent), filepath.Base(path)))
		}
		resolved = path
	}
	return strings.ToLower(resolved)
}

func destination(base string, reserved map[string]bool, mode string) (string, bool, error) {
	path := base
	for number := 1; ; number++ {
		info, err := os.Lstat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", false, err
		}
		protected := reserved[pathKey(path)]
		if !protected && info == nil {
			return path, false, nil
		}
		if mode == "rename" {
			path = fmt.Sprintf("%s-%d.mp4", strings.TrimSuffix(base, ".mp4"), number)
			continue
		}
		if info != nil && info.IsDir() {
			return "", false, fmt.Errorf("destination is a directory: %s", path)
		}
		if mode == "skip" {
			return path, true, nil
		}
		if protected {
			return "", false, fmt.Errorf("destination would replace a source or batch output: %s", path)
		}
		return path, false, nil
	}
}
