// SPDX-License-Identifier: GPL-3.0-or-later
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Keep only a bounded prefix while draining the pipe so the child never
// blocks on a full diagnostics buffer.
type prefixBuffer struct {
	buf      bytes.Buffer
	limit    int
	exceeded bool
}

func (b *prefixBuffer) Write(p []byte) (int, error) {
	n := min(len(p), b.limit-b.buf.Len())
	b.exceeded = b.exceeded || n < len(p)
	b.buf.Write(p[:n])
	return len(p), nil
}

func (b *prefixBuffer) String() string { return b.buf.String() }

func capture(ctx context.Context, timeout time.Duration, limit int, bin string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var out = prefixBuffer{limit: limit}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = 2 * time.Second
	cmd.Stdout = &out
	diagnostics := prefixBuffer{limit: 8192}
	cmd.Stderr = &diagnostics
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(bin), ctx.Err())
	}
	if out.exceeded {
		return nil, fmt.Errorf("%s output exceeded %d bytes", filepath.Base(bin), limit)
	}
	if err != nil && diagnostics.buf.Len() > 0 {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(diagnostics.String()))
	}
	return out.buf.Bytes(), err
}

// Prefer an explicitly configured PATH. Never use relative entries or
// world-writable executables and install directories on Unix.
func tool(name string) (string, error) {
	paths := filepath.SplitList(os.Getenv("PATH"))
	if exe, err := os.Executable(); err == nil {
		paths = append(paths, filepath.Dir(exe))
	}
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	for _, dir := range paths {
		if !filepath.IsAbs(dir) {
			continue
		}
		path, err := filepath.EvalSymlinks(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if runtime.GOOS != "windows" {
			parent, err := os.Stat(filepath.Dir(path))
			if err != nil || parent.Mode().Perm()&0002 != 0 || info.Mode().Perm()&0002 != 0 {
				continue
			}
		}
		if _, err := exec.LookPath(path); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("cannot find a trusted %s on PATH or beside Makeproxies", name)
}

type names map[string]bool

func listed(text string) names {
	result := make(names)
	for _, name := range strings.Fields(text) {
		result[name] = true
	}
	return result
}

type features struct{ encoders, filters, accelerators, decoders names }

var capabilities struct {
	sync.Mutex
	path     string
	info     os.FileInfo
	features features
	verified map[string]time.Time
}

func (b *batch) setupTools(ctx context.Context) error {
	var err error
	if b.ffmpeg, err = tool("ffmpeg"); err != nil {
		return err
	}
	if b.ffprobe, err = tool("ffprobe"); err != nil {
		return err
	}
	info, err := os.Stat(b.ffmpeg)
	if err != nil {
		return err
	}
	b.logger.Printf("FFmpeg %s · FFprobe %s", b.ffmpeg, b.ffprobe)
	cache := &capabilities
	cache.Lock()
	defer cache.Unlock()
	if cache.path != b.ffmpeg || cache.info == nil || !os.SameFile(info, cache.info) || cache.info.Size() != info.Size() || !cache.info.ModTime().Equal(info.ModTime()) {
		var f features
		queries := map[string]*names{"-encoders": &f.encoders, "-filters": &f.filters, "-hwaccels": &f.accelerators}
		if runtime.GOOS == "darwin" {
			queries["-decoders"] = &f.decoders
		}
		var group sync.WaitGroup
		errs := make(chan error, len(queries))
		for flag, dest := range queries {
			group.Add(1)
			go func() {
				defer group.Done()
				data, err := capture(ctx, 10*time.Second, 2<<20, b.ffmpeg, "-hide_banner", flag)
				if err != nil {
					errs <- fmt.Errorf("FFmpeg %s: %w", flag, err)
					return
				}
				*dest = listed(string(data))
			}()
		}
		group.Wait()
		close(errs)
		if err := <-errs; err != nil {
			return err
		}
		cache.path, cache.info, cache.features, cache.verified = b.ffmpeg, info, f, make(map[string]time.Time)
	}
	b.features = cache.features
	b.encoders = maps.Clone(cache.features.encoders)
	if b.opts.mode == "hardware" {
		b.opts.noOverlays = true
	} else if !b.opts.noOverlays && !b.filters["drawtext"] {
		fmt.Fprintln(b.stderr, "FFmpeg has no drawtext filter. Overlays disabled.")
		b.opts.noOverlays = true
	}
	// Test advertised encoders against an actual device without writing a file.
	// Keep successful checks briefly. A busy device gets another chance next batch.
	if !b.opts.dry && b.opts.mode != "cpu" && b.filters["color"] {
		for _, family := range []string{"videotoolbox", "nvenc", "qsv", "amf"} {
			if (runtime.GOOS == "darwin") != (family == "videotoolbox") {
				continue
			}
			encoder := b.opts.codec + "_" + family
			if !b.encoders[encoder] {
				continue
			}
			w, h := b.opts.dimensions()
			size := fmt.Sprintf("%dx%d", w, h)
			key := encoder + size
			if time.Since(cache.verified[key]) < 5*time.Minute {
				continue
			}
			args := []string{"-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=s=" + size, "-frames:v", "1", "-c:v", encoder}
			if family == "videotoolbox" {
				args = append(args, "-allow_sw", "0")
			}
			_, err := capture(ctx, 10*time.Second, 4096, b.ffmpeg, append(args, "-f", "null", "-")...)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				fmt.Fprintf(b.stderr, "%s failed its device check (%v)\n", encoder, err)
				// Strict mode must still try the actual hardware graph.
				if b.opts.mode != "hardware" {
					delete(b.encoders, encoder)
				}
				continue
			}
			cache.verified[key] = time.Now()
			b.logger.Printf("Verified %s at %s", encoder, size)
		}
	}
	return ctx.Err()
}

func (b *batch) validateLUT(ctx context.Context, path string) error {
	b.lutMu.Lock()
	defer b.lutMu.Unlock()
	if err, ok := b.luts[path]; ok {
		return err
	}
	info, err := os.Lstat(path)
	if err == nil && (!info.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(path), ".cube") || info.Size() > 128<<20) {
		err = errors.New("expected a regular .cube file up to 128 MiB")
	}
	if err == nil {
		_, err = capture(ctx, 20*time.Second, 4096, b.ffmpeg, "-v", "error", "-nostdin", "-f", "lavfi", "-i", "color=s=16x16", "-vf", "lut3d=file="+filterValue(filepath.ToSlash(path))+":interp=tetrahedral", "-frames:v", "1", "-f", "null", "-")
	}
	if err != nil {
		err = fmt.Errorf("cannot validate LUT %s: %w", path, err)
	}
	b.luts[path] = err
	return err
}
