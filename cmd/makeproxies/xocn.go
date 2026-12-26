// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Sony embeds non-real-time XML near the beginning of the MXF header.
// FFprobe reports an unknown video codec on these clips but exposes the
// original PCM tracks, edit rate, timecode and duration.
var (
	rawCodec  = regexp.MustCompile(`<VideoFrame\b[^>]*\bvideoCodec="(X-OCN[A-Za-z0-9_:.\-]*)"`)
	rawFrames = regexp.MustCompile(`<Duration\s+value="([0-9]+)"`)
	rawDate   = regexp.MustCompile(`<CreationDate\s+value="([^"]{10,40})"`)
)

func inspectSony(c *clip, path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	header, _ := io.ReadAll(io.LimitReader(f, 512<<10))
	if m := rawDate.FindSubmatch(header); m != nil {
		if date, err := time.Parse(time.RFC3339, string(m[1])); err == nil {
			c.folderDate = date.Format(time.DateOnly)
			c.created = date.Format(time.RFC3339Nano)
		}
	}
	if m := rawCodec.FindSubmatch(header); m != nil {
		c.xocn = string(m[1])
		if n := rawFrames.FindSubmatch(header); n != nil {
			c.expectedFrames, _ = strconv.Atoi(string(n[1]))
		}
	}
}

func resolveRate(rate string) string {
	switch rate {
	case "24000/1001":
		return "23.976"
	case "30000/1001":
		return "29.97"
	case "60000/1001":
		return "59.94"
	case "120000/1001":
		return "119.88"
	case "24/1", "25/1", "30/1", "50/1", "60/1", "100/1", "120/1":
		return strings.TrimSuffix(rate, "/1")
	}
	return ""
}

func cameraProxy(file string) (string, error) {
	dir := filepath.Dir(file)
	stem := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	for _, folder := range []string{dir, filepath.Join(dir, "Sub"), filepath.Join(filepath.Dir(dir), "Sub")} {
		for _, ext := range []string{".mp4", ".MP4"} {
			path := filepath.Join(folder, stem+"S03"+ext)
			if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
				return path, nil
			}
		}
	}
	return "", fmt.Errorf("missing camera proxy %sS03.mp4 in clip folder or Sub", stem)
}

// Reserve companions even when only the MXF was selected. When scanning a
// card recursively, avoid encoding both an original and its paired S03.
func (b *batch) reserveSources(files []string) []string {
	paired := make(map[string]bool)
	for _, file := range files {
		b.reserved[pathKey(file)] = true
		if (b.opts.xocn != "resolve" && b.opts.xocn != "s03") || !strings.EqualFold(filepath.Ext(file), ".mxf") {
			continue
		}
		path, err := cameraProxy(file)
		if err != nil {
			continue
		}
		var c clip
		inspectSony(&c, file)
		if c.xocn != "" {
			key := pathKey(path)
			paired[key] = true
			b.reserved[key] = true
		}
	}
	if len(paired) == 0 {
		return files
	}
	return slices.DeleteFunc(files, func(path string) bool { return paired[pathKey(path)] })
}

func (b *batch) planRaw(ctx context.Context, c *clip, file string) error {
	if c.expectedFrames <= 0 || resolveRate(c.video.Rate) == "" {
		return fmt.Errorf("%s: missing frame count or unsupported edit rate %q", c.xocn, c.video.Rate)
	}
	switch b.opts.xocn {
	case "resolve":
		if b.opts.mode == "hardware" {
			return errors.New("X-OCN requires Resolve before VideoToolbox; choose auto mode")
		}
		w, h := b.opts.dimensions()
		fmt.Fprintf(b.out, "%s · %s → Resolve Studio → ProRes LT %dx%d\n", file, c.xocn, w, h)
		c.video = stream{Type: "video", Codec: "prores", Width: w, Height: h, PixelFormat: "yuv422p10le", SAR: "1:1", FPS: c.video.Rate, Rate: c.video.Rate}
		c.videoInput = "<temporary>/video.mov"
	case "s03":
		path, err := cameraProxy(file)
		if err != nil {
			return err
		}
		proxy, err := probe(ctx, b.ffprobe, path)
		if err != nil {
			return err
		}
		if proxy.video.Frames != strconv.Itoa(c.expectedFrames) || proxy.video.FPS != c.video.Rate ||
			(proxy.timecode != "" && c.timecode != "" && proxy.timecode != c.timecode) {
			return errors.New("S03 frame count, edit rate or timecode differs from the X-OCN original")
		}
		fmt.Fprintf(b.out, "%s · %s → camera proxy %s\n", file, c.xocn, path)
		c.videoInput = path
		c.video = proxy.video
	default:
		return fmt.Errorf("%s requires a decoder. Select Sony X-OCN with x or use --x-ocn resolve (Resolve Studio) or --x-ocn s03 (camera proxy)", c.xocn)
	}
	return nil
}

//go:embed resolve.lua
var resolveScript []byte

// Resolve has one foreground project. Never render two clips at once.
var renderSlot = make(chan struct{}, 1)

func fuscript() string {
	switch runtime.GOOS {
	case "darwin":
		return "/Applications/DaVinci Resolve/DaVinci Resolve.app/Contents/Libraries/Fusion/fuscript"
	case "windows":
		return filepath.Join(os.Getenv("ProgramFiles"), "Blackmagic Design", "DaVinci Resolve", "fuscript.exe")
	default:
		return "/opt/resolve/libs/Fusion/fuscript"
	}
}

func (b *batch) renderRaw(ctx context.Context, job conversion, dir string) error {
	select {
	case renderSlot <- struct{}{}:
		defer func() { <-renderSlot }()
	case <-ctx.Done():
		return ctx.Err()
	}
	script := filepath.Join(dir, "render.lua")
	if err := os.WriteFile(script, resolveScript, 0600); err != nil {
		return err
	}
	if !filepath.IsAbs(fuscript()) {
		return errors.New("cannot locate Resolve Studio")
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Hour)
	defer cancel()
	cmd := exec.CommandContext(ctx, fuscript(), "-l", "lua", script)
	v := job.media.video
	cmd.Env = append(os.Environ(), "MP_WORK="+dir, "MP_SOURCE="+job.file, "MP_PROJECT="+filepath.Base(dir),
		"MP_WIDTH="+strconv.Itoa(v.Width), "MP_HEIGHT="+strconv.Itoa(v.Height), "MP_FPS="+resolveRate(v.Rate))
	cmd.Cancel = func() error { return os.WriteFile(filepath.Join(dir, "cancel"), nil, 0600) }
	cmd.WaitDelay = 15 * time.Second
	cmd.Stderr = b.stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("cannot run Resolve Studio fuscript: %w", err)
	}
	scanner := bufio.NewScanner(out)
	complete := false
	var failure string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case line == "MP_COMPLETE":
			complete = true
		case strings.HasPrefix(line, "MP_PROGRESS "):
			percent, _ := strconv.ParseFloat(strings.TrimPrefix(line, "MP_PROGRESS "), 64)
			if b.events != nil {
				b.events <- jobEvent{index: job.index, rawStage: true, progress: min(100, max(0, int(percent)))}
			}
		case strings.HasPrefix(line, "MP_ERROR "):
			failure = strings.TrimPrefix(line, "MP_ERROR ")
		case line != "":
			fmt.Fprintln(b.out, line)
		}
	}
	if scanner.Err() != nil {
		out.Close()
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("Resolve Studio: %w", err)
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if failure != "" {
		return fmt.Errorf("Resolve Studio: %s", failure)
	}
	if !complete {
		return errors.New("Resolve did not confirm completion. Check Local external scripting and the render log")
	}
	const codec = "prores"
	rendered, err := probe(ctx, b.ffprobe, filepath.Join(dir, "video.mov"))
	if err != nil {
		return err
	}
	v = rendered.video
	w, h := b.opts.dimensions()
	if v.Codec != codec || v.Width != w || v.Height != h || v.Frames != strconv.Itoa(job.media.expectedFrames) || v.FPS != job.media.video.FPS {
		return fmt.Errorf("unexpected X-OCN render %s %dx%d, %s frames at %s (expected %s %dx%d, %d at %s)", v.Codec, v.Width, v.Height, v.Frames, v.FPS, codec, w, h, job.media.expectedFrames, job.media.video.FPS)
	}
	return nil
}
