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
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

type batch struct {
	opts                                      options
	dir, ffmpeg, ffprobe                      string
	encoders, filters, accelerators, decoders string
	out, stderr                               batchWriter
	logger                                    *log.Logger
	events                                    jobWriter
	showPercent                               bool
	outputs                                   sync.Mutex
	reserved                                  map[string]bool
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
	logger := log.New(file, "", log.LstdFlags|log.Lmicroseconds)
	logger.Printf("Makeproxies %s started. Jobs: %d. Output: %s. Dry run: %t", version, o.jobs, dir, o.dry)
	events, _ := out.(jobWriter)
	if events != nil {
		events <- jobEvent{logPath: file.Name()}
	}
	var mu sync.Mutex
	b := batch{
		opts: o, dir: dir, logger: logger, events: events,
		out: batchWriter{&mu, out, logger}, stderr: batchWriter{&mu, stderr, logger},
		showPercent: terminal(out) && o.jobs == 1,
		reserved:    make(map[string]bool),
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
	if b.events != nil {
		b.events <- jobEvent{files: files}
	}
	if len(files) == 0 {
		fmt.Fprintln(b.out, "No MXF or MP4 clips found.")
		return 0
	}
	if err := b.setupTools(ctx); err != nil {
		fmt.Fprintln(b.stderr, err)
		return 1
	}
	for _, file := range files {
		b.reserved[pathKey(file)] = true
	}
	// Plan in discovery order. Each slot covers probing through publication.
	// Workers write separate result entries, read only after Wait.
	results := make([]clipStatus, len(files))
	slots := make(chan struct{}, min(b.opts.jobs, len(files)))
	var workers sync.WaitGroup
	for index, file := range files {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		if b.events != nil {
			b.events <- jobEvent{index: index, status: reading}
			fmt.Fprintf(b.out, "[%d/%d] %s\n", index+1, len(files), file)
		}
		job, skip, err := b.prepare(ctx, index, file)
		if err != nil || skip || b.opts.dry {
			if err == nil && !skip {
				args := command(b.opts, job.media, job.candidates[0], job.audio, file, job.path)
				fmt.Fprintln(b.out, displayCommand(b.ffmpeg, args))
			}
			results[index] = b.finish(ctx, job, job.path, skip, err)
			<-slots
			continue
		}
		workers.Add(1)
		go func() {
			defer workers.Done()
			defer func() { <-slots }()
			path, skip, err := b.encode(ctx, job)
			results[index] = b.finish(ctx, job, path, skip, err)
		}()
	}
	workers.Wait()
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

func (b *batch) setupTools(ctx context.Context) error {
	var err error
	b.ffmpeg, err = tool("ffmpeg")
	if err != nil {
		return err
	}
	b.ffprobe, err = tool("ffprobe")
	if err != nil {
		return err
	}
	capabilities := func(option string) string {
		data, _ := exec.CommandContext(ctx, b.ffmpeg, "-hide_banner", option).Output()
		return string(data)
	}
	b.encoders, b.filters, b.accelerators = capabilities("-encoders"), capabilities("-filters"), capabilities("-hwaccels")
	if runtime.GOOS == "darwin" {
		b.decoders = capabilities("-decoders")
	}
	if b.opts.mode == "hardware" {
		b.opts.noOverlays = true
	} else if !b.opts.noOverlays && !strings.Contains(b.filters, " drawtext ") {
		fmt.Fprintln(b.stderr, "FFmpeg has no drawtext filter. Overlays disabled.")
		b.opts.noOverlays = true
	}
	return ctx.Err()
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
	if !o.noLUT {
		c.lut = findLUT(o, file, b.stderr)
	}
	if o.verbose {
		b.logger.Printf("Metadata for %s: %+v", file, c)
	}
	job.media = c
	job.candidates = plans(o, c, runtime.GOOS, b.encoders, b.filters, b.accelerators)
	job.audio = selectAudio(runtime.GOOS, c.audioCodecs, b.encoders, b.decoders)
	b.outputs.Lock()
	defer b.outputs.Unlock()
	path, skip, err := destination(job.base, b.reserved, o.overwrite)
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

func findLUT(o options, file string, stderr io.Writer) string {
	name := sonyLUT(file)
	if name == "" {
		return ""
	}
	executable, _ := os.Executable()
	candidates := []string{filepath.Join(filepath.Dir(executable), "lut", name), filepath.Join("lut", name)}
	if o.lutFile != "" {
		candidates = []string{o.lutFile}
	}
	for _, path := range candidates {
		abs, err := filepath.Abs(path)
		if err == nil {
			if info, err := os.Stat(abs); err == nil && info.Mode().IsRegular() {
				return abs
			}
		}
	}
	fmt.Fprintf(stderr, "%s: Sony profile detected, LUT unavailable (%s)\n", file, name)
	return ""
}

func (b *batch) encode(ctx context.Context, job conversion) (string, bool, error) {
	c, candidates, audio := job.media, job.candidates, job.audio
	file, o, stderr := job.file, b.opts, b.stderr
	dir := filepath.Dir(job.path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", false, err
	}
	temp, err := os.CreateTemp(dir, ".makeproxies-*.mp4")
	if err != nil {
		return "", false, err
	}
	defer os.Remove(temp.Name())
	if err := temp.Close(); err != nil {
		return "", false, err
	}
	for i, p := range candidates {
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		label := p.encoder
		switch p.path {
		case vtScale:
			label += " / videotoolbox_vld / scale_vt"
		case vtUpload:
			label += " / hwupload / scale_vt"
		case vtDecode:
			label += " / videotoolbox decode"
		}
		run := func(stderr io.Writer) error {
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
			args := command(o, c, p, audio, file, temp.Name())
			if o.verbose {
				b.logger.Print("FFmpeg command: ", displayCommand(b.ffmpeg, args))
			}
			cmd := exec.CommandContext(ctx, b.ffmpeg, args...)
			return b.runFFmpeg(cmd, job, stderr)
		}
		if audio.encoder == "aac_at" || slices.ContainsFunc(audio.decoders, func(name string) bool { return name != "" }) {
			var diagnostics strings.Builder
			err = run(io.MultiWriter(stderr, &diagnostics))
			if err != nil && ctx.Err() == nil && audioToolboxError.MatchString(diagnostics.String()) {
				fmt.Fprintln(stderr, file, "AudioToolbox failed. Retrying with FFmpeg audio.")
				audio = audioPipeline{encoder: "aac"}
				err = run(stderr)
			}
		} else {
			err = run(stderr)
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
		return b.publish(job, temp.Name())
	}
	return "", false, errors.New("no encoding pipeline")
}

var audioToolboxError = regexp.MustCompile(`\[(dec:[a-z0-9_]+_at|enc:aac_at) @|AudioToolbox [^\n]*error`)

func (b *batch) runFFmpeg(cmd *exec.Cmd, job conversion, stderr io.Writer) error {
	cmd.Stderr = stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	scanner := bufio.NewScanner(pipe)
	last := -1
	showPercent := b.showPercent
	out := b.out.stream
	for scanner.Scan() {
		line := scanner.Text()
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
	return cmd.Wait()
}
