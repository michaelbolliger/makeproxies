// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type batch struct {
	opts                 options
	dir, ffmpeg, ffprobe string
	features
	cpuSlots    chan struct{}
	lutDir      string
	lutMu       sync.Mutex
	luts        map[string]error
	rootKey     string
	unavailable sync.Map
	out, stderr batchWriter
	logger      *log.Logger
	events      jobWriter
	showPercent bool
	outputs     sync.Mutex
	reserved    map[string]bool
}

type conversion struct {
	index                 int
	file, base, path, key string
	media                 clip
	candidates            []pipeline
	audio                 audioPipeline
}

func convert(ctx context.Context, o options, out, stderr io.Writer) int {
	if err := validate(o); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	dir, err := filepath.Abs(o.output)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	file, err := openLog(o, dir)
	if err != nil {
		fmt.Fprintln(stderr, "Cannot open log:", err)
		return 1
	}
	defer file.Close()
	logger := log.New(safeLog{file}, "", log.LstdFlags|log.Lmicroseconds)
	logger.Printf("Makeproxies %s started. Requested jobs: %d. Output: %s. Dry run: %t", version, o.jobs, dir, o.dry)
	events, _ := out.(jobWriter)
	if events != nil {
		events <- jobEvent{logPath: file.Name()}
	}
	var mu sync.Mutex
	b := batch{
		opts: o, dir: dir, rootKey: pathKey(dir), luts: make(map[string]error), logger: logger, events: events,
		out: batchWriter{&mu, out, logger}, stderr: batchWriter{&mu, stderr, logger},
		reserved: make(map[string]bool),
	}
	code := b.run(ctx)
	if ctx.Err() != nil {
		logger.Print("Batch cancelled")
		return 130
	}
	return code
}

func (b *batch) run(ctx context.Context) int {
	files, err := discover(ctx, b.opts, b.dir)
	if err != nil {
		fmt.Fprintln(b.stderr, err)
		return 1
	}
	files = b.reserveSources(files)
	if b.events != nil {
		b.events <- jobEvent{files: files}
	}
	if len(files) == 0 {
		fmt.Fprintln(b.out, "No MXF, MP4 or MOV clips found.")
		return 0
	}
	if err := b.setupTools(ctx); err != nil {
		fmt.Fprintln(b.stderr, err)
		return 1
	}
	if !b.opts.noLUT && b.opts.lutFile == "" {
		exe, err := os.Executable()
		if err != nil {
			fmt.Fprintln(b.stderr, err)
			return 1
		}
		b.lutDir = filepath.Join(filepath.Dir(exe), "lut")
		if !hasSonyLUT(b.lutDir) {
			b.logger.Printf("No automatic Sony LUTs in %s. Skipping profile detection.", b.lutDir)
			b.opts.noLUT = true
		}
	}
	results := b.process(ctx, files)
	if ctx.Err() != nil {
		return 130
	}
	counts := make(map[clipStatus]int)
	for _, result := range results {
		counts[result]++
	}
	label := "Converted"
	if b.opts.dry {
		label = "Planned"
	}
	fmt.Fprintf(b.out, "%s %d · Skipped %d · Failed %d\n", label, counts[saved], counts[kept], counts[rejected])
	if counts[rejected] > 0 {
		return 1
	}
	return 0
}

func (b *batch) prepare(ctx context.Context, index int, file string) (conversion, bool, error) {
	o := b.opts
	name := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file)) + o.suffix + ".mp4"
	job := conversion{index: index, file: file, base: filepath.Join(b.dir, name)}
	if !o.sort && !o.dry && o.overwrite == "skip" {
		b.outputs.Lock()
		_, skip, err := destination(job.base, b.reserved, o.overwrite)
		b.outputs.Unlock()
		if err != nil || skip {
			return job, skip, err
		}
	}
	c, err := probe(ctx, b.ffprobe, file)
	if err != nil {
		return job, false, err
	}
	if o.sort {
		date := c.folderDate
		if date == "" {
			info, err := os.Stat(file)
			if err != nil {
				return job, false, err
			}
			date = info.ModTime().Local().Format(time.DateOnly)
			b.logger.Printf("%s: no usable embedded date, using file modification date %s", file, date)
		}
		job.base = filepath.Join(b.dir, date, name)
	}
	if c.xocn != "" {
		if err := b.planRaw(ctx, &c, file); err != nil {
			return job, false, err
		}
	} else if !o.noLUT {
		c.lut, err = b.findLUT(file)
		if err != nil {
			return job, false, err
		}
		if c.lut != "" {
			if err := b.validateLUT(ctx, c.lut); err != nil {
				return job, false, err
			}
		}
	}
	if o.verbose {
		b.logger.Printf("Metadata for %s: %+v", file, c)
	}
	job.media = c
	job.candidates = b.plans(o, c, runtime.GOOS)
	job.audio = b.selectAudio(runtime.GOOS, c.audioCodecs)
	return job, false, nil
}

func (b *batch) reserve(job conversion) (conversion, bool, error) {
	b.outputs.Lock()
	defer b.outputs.Unlock()
	if err := b.checkDir(filepath.Dir(job.base)); err != nil {
		return job, false, err
	}
	path, skip, err := destination(job.base, b.reserved, b.opts.overwrite)
	if err != nil || skip {
		return job, skip, err
	}
	if len(job.candidates) == 0 {
		return job, false, errors.New("clip or FFmpeg build cannot use the strict VideoToolbox pipeline")
	}
	job.path, job.key = path, pathKey(path)
	b.reserved[job.key] = true
	return job, false, nil
}

func (b *batch) finish(ctx context.Context, job conversion, path string, skip bool, err error) clipStatus {
	event := jobEvent{index: job.index, status: saved}
	switch {
	case err != nil && ctx.Err() != nil:
		event.status = stopped
	case err != nil:
		event.status, event.text = rejected, err.Error()
		fmt.Fprintf(b.stderr, "%s: %v\n", job.file, err)
	case skip:
		event.status = kept
		fmt.Fprintln(b.out, "Skipped existing destination for", job.file)
	case !b.opts.dry:
		fmt.Fprintln(b.out, "Saved", path)
	}
	if b.events != nil {
		b.events <- event
	}
	return event.status
}

// Keep publication and late renames atomic with respect to reservations.
// Link also prevents another process's newly created proxy being overwritten.
func (b *batch) publish(job conversion, temp string) (string, bool, error) {
	b.outputs.Lock()
	defer b.outputs.Unlock()
	path := job.path
	if err := b.checkDir(filepath.Dir(path)); err != nil {
		return "", false, err
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", false, fmt.Errorf("refusing symlink destination: %s", path)
	}
	if pathKey(path) != job.key && b.opts.overwrite == "overwrite" {
		return "", false, fmt.Errorf("destination changed during encoding: %s", path)
	}
	if b.opts.overwrite == "overwrite" {
		return path, false, os.Rename(temp, path)
	}
	for {
		err := os.Link(temp, path)
		if !errors.Is(err, os.ErrExist) {
			return path, false, err
		}
		if b.opts.overwrite == "skip" {
			return path, true, nil
		}
		path, _, err = destination(job.base, b.reserved, "rename")
		if err != nil {
			return "", false, err
		}
		b.reserved[pathKey(path)] = true
	}
}

func hasSonyLUT(dir string) bool {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	for _, name := range []string{sonyCine, sonyGamut} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

func (b *batch) findLUT(file string) (string, error) {
	name := sonyLUT(file)
	if name == "" {
		return "", nil
	}
	if b.opts.lutFile != "" {
		return filepath.Abs(b.opts.lutFile)
	}
	path := filepath.Join(b.lutDir, name)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(b.stderr, "%s: Sony profile detected, LUT unavailable (%s)\n", file, name)
		return "", nil
	}
	return path, nil
}

func (b *batch) encode(ctx context.Context, job conversion) (string, bool, error) {
	c, candidates, audio := job.media, job.candidates, job.audio
	file, o, stderr := job.file, b.opts, b.stderr
	temp, err := b.staging(filepath.Dir(job.path))
	if err != nil {
		return "", false, err
	}
	defer os.Remove(filepath.Dir(temp))
	defer os.Remove(temp)
	if c.xocn != "" && o.xocn == "resolve" {
		work, err := os.MkdirTemp("", "Makeproxies-")
		if err != nil {
			return "", false, err
		}
		defer os.RemoveAll(work)
		if b.events != nil {
			b.events <- jobEvent{index: job.index, rawStage: true}
		}
		if err := b.renderRaw(ctx, job, work); err != nil {
			return "", false, err
		}
		c.videoInput = filepath.Join(work, "video.mov")
	}
	for i, p := range candidates {
		key := decodeKey{c.video.Codec, c.video.PixelFormat, c.video.FieldOrder, c.video.Width, c.video.Height}
		if (p.path == vtScale || p.path == vtDecode) && o.mode != "hardware" {
			if _, bad := b.unavailable.Load(key); bad {
				continue
			}
		}
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		label := p.encoder
		if c.video.interlaced() {
			if p.scalesOnMac() {
				label += " / yadif_videotoolbox"
			} else {
				label += " / yadif"
			}
		}
		switch p.path {
		case vtScale:
			label += " / videotoolbox_vld / scale_vt"
		case vtUpload:
			label += " / hwupload / scale_vt"
		case vtDecode:
			label += " / videotoolbox decode"
		}
		run := func(stderr io.Writer) error {
			if softwareEncoder(p.encoder) {
				select {
				case b.cpuSlots <- struct{}{}:
					defer func() { <-b.cpuSlots }()
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			attempt := label
			audioLabel := ""
			if len(c.audioCodecs) > 0 {
				audioLabel = audio.encoder
				attempt += " / " + audio.encoder
			}
			if b.events != nil {
				b.events <- jobEvent{index: job.index, video: p, audio: audioLabel, duration: c.seconds, filtered: !p.direct(o, c)}
			}
			fmt.Fprintf(b.out, "%s · %s\n", file, attempt)
			args := command(o, c, p, audio, file, temp)
			if o.verbose {
				b.logger.Print("FFmpeg command: ", displayCommand(b.ffmpeg, args))
			}
			return b.runFFmpeg(ctx, args, job, stderr, 2*time.Minute)
		}
		for {
			diagnostics := prefixBuffer{limit: 64 << 10}
			err = run(io.MultiWriter(stderr, &diagnostics))
			if ctx.Err() != nil {
				return "", false, ctx.Err()
			}
			if err == nil {
				break
			}
			if errors.Is(err, errStalled) {
				return "", false, err
			}
			failure := classify(diagnostics.String())
			if failure == terminalError {
				return "", false, fmt.Errorf("input, filter or output error: %w", err)
			}
			if failure == unsupportedDecode && (p.path == vtScale || p.path == vtDecode) {
				b.unavailable.Store(key, true)
			}
			if !audio.fallback(failure) {
				break
			}
			fmt.Fprintln(stderr, file, "Retrying the failed AudioToolbox stage in software.")
		}
		if err != nil {
			if i+1 < len(candidates) && ctx.Err() == nil {
				fmt.Fprintln(stderr, file, "Encoding failed. Trying the next pipeline.")
				continue
			}
			return "", false, err
		}
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		return b.verifyAndPublish(ctx, job, temp)
	}
	return "", false, errors.New("no encoding pipeline")
}

var errStalled = errors.New("FFmpeg stopped making progress")

func (b *batch) runFFmpeg(ctx context.Context, args []string, job conversion, stderr io.Writer, timeout time.Duration) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	cmd := exec.CommandContext(ctx, b.ffmpeg, args...)
	cmd.WaitDelay = 2 * time.Second
	cmd.Stderr = stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	watchdog := time.AfterFunc(timeout, func() { cancel(errStalled) })
	defer watchdog.Stop()
	var frame, us int64
	scanner := bufio.NewScanner(pipe)
	last := -1
	showPercent := b.showPercent
	out := b.out.stream
	for scanner.Scan() {
		line := scanner.Text()
		key, s, _ := strings.Cut(line, "=")
		if key == "frame" || key == "out_time_us" {
			value, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
			if key == "frame" && value > frame {
				frame = value
				watchdog.Reset(timeout)
			}
			if key == "out_time_us" && value > us {
				us = value
				watchdog.Reset(timeout)
			}
		}
		if speed, ok := strings.CutPrefix(line, "speed="); ok && b.events != nil {
			b.events <- jobEvent{index: job.index, speed: strings.TrimSpace(speed), progress: max(0, last)}
		}
		if value, ok := progress(line, job.media.seconds); ok && value != last {
			if showPercent {
				fmt.Fprintf(out, "\r%3d%%", value)
			}
			last = value
		}
	}
	if last >= 0 && showPercent {
		fmt.Fprintln(out)
	}
	if scanner.Err() != nil {
		cancel(scanner.Err())
	}
	err = cmd.Wait()
	watchdog.Stop()
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return err
}
