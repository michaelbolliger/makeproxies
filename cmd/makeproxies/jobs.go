package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

type clipStatus int

const (
	waiting clipStatus = iota
	reading
	saved
	kept
	rejected
	stopped
)

type jobEvent struct {
	rawStage     bool
	logPath      string
	text         string
	files        []string
	index        int
	status       clipStatus
	video        pipeline
	filtered     bool
	audio, speed string
	duration     float64
	progress     int
	done         bool
	code         int
}

// FFmpeg and the converter send events from different goroutines.
// Only the screen loop mutates the visible batch.
type jobWriter chan jobEvent

func (w jobWriter) Write(data []byte) (int, error) {
	w <- jobEvent{text: string(data)}
	return len(data), nil
}

type clipProgress struct {
	resolving, resolved bool
	percent             int
	video               pipeline
	filtered            bool
	audio, speed        string
	duration            float64
}

type jobView struct {
	cancel                     context.CancelFunc
	events                     jobWriter
	title, logPath, failure    string
	files                      []string
	status                     []clipStatus
	active                     map[int]*clipProgress
	index                      int
	converted, skipped, failed int
	details                    bool
	lines, wrapped             []string
	partial                    string
	width, offset, rendered    int
	follow                     bool
}

func (u *ui) startJob(ctx context.Context) {
	opts := u.opts
	ctx, cancel := context.WithCancel(ctx)
	events := make(jobWriter, 64)
	u.job = &jobView{title: "Scanning…", events: events, cancel: cancel, follow: true}
	go func() {
		code := convert(ctx, opts, events, events)
		if ctx.Err() != nil {
			code = 130
		}
		events <- jobEvent{done: true, code: code}
	}()
}

func (u *ui) stop() {
	if u.job != nil && u.job.events != nil {
		u.job.cancel()
		for msg := range u.job.events {
			if msg.done {
				break
			}
		}
	}
}

const (
	maxLines     = 1024
	maxLineBytes = 2048
)

func (j *jobView) appendText(text string) {
	lines := strings.Split(j.partial+text, "\n")
	for i, s := range lines {
		if len(s) > maxLineBytes {
			lines[i] = s[:maxLineBytes] + "…"
		}
	}
	j.partial = strings.Clone(lines[len(lines)-1])
	for _, line := range lines[:len(lines)-1] {
		if len(j.lines) >= maxLines {
			j.lines = append([]string(nil), j.lines[maxLines/4:]...)
			j.wrapped = nil
			j.rendered = 0
			j.offset = 0
		}
		j.lines = append(j.lines, strings.Clone(line))
	}
}

func (u *ui) updateJob(msg jobEvent) {
	j := u.job
	switch {
	case msg.done:
		j.cancel()
		if j.partial != "" {
			j.appendText("\n")
		}
		j.events = nil
		u.exitCode = msg.code
		switch {
		case msg.code == 130:
			j.title = "Cancelled"
			for index := range j.active {
				j.status[index] = stopped
			}
			clear(j.active)
		case msg.code != 0:
			j.title = "Finished with errors"
		case len(j.files) == 0:
			j.title = "No MXF, MP4 or MOV clips found"
		default:
			j.title = "Batch complete"
		}
	case msg.logPath != "":
		j.logPath = msg.logPath
	case msg.files != nil:
		j.active = make(map[int]*clipProgress)
		j.files = msg.files
		j.status = make([]clipStatus, len(j.files))
	case msg.status != waiting:
		if msg.status != reading {
			delete(j.active, msg.index)
		}
		j.index = msg.index
		j.status[msg.index] = msg.status
		switch msg.status {
		case reading:
			if len(j.active) == 0 {
				j.title = "Reading media…"
			}
			j.active[msg.index] = &clipProgress{}
		case saved:
			j.converted++

		case kept:
			j.skipped++
		case rejected:
			j.failed++
			j.failure = msg.text
		}
	case msg.rawStage:
		j.title = "Resolve · X-OCN → ProRes"
		j.active[msg.index] = &clipProgress{resolving: true, percent: msg.progress}
	case msg.video.encoder != "":
		j.title = "Transcoding"
		prev := j.active[msg.index]
		resolved := prev != nil && (prev.resolving || prev.resolved)
		j.active[msg.index] = &clipProgress{resolved: resolved, video: msg.video, audio: msg.audio, duration: msg.duration, filtered: msg.filtered}
	case msg.text != "":
		j.appendText(msg.text)
	default:
		if active := j.active[msg.index]; active != nil {
			active.percent, active.speed = msg.progress, msg.speed
		}
	}
}

func (u *ui) jobKey(e *tcell.EventKey) bool {
	j := u.job
	if j.details {
		switch e.Key() {
		case tcell.KeyUp, tcell.KeyDown, tcell.KeyPgUp, tcell.KeyPgDn, tcell.KeyHome, tcell.KeyEnd:
			j.follow = e.Key() == tcell.KeyEnd
			j.offset = move(e.Key(), j.offset, len(j.wrapped), u.pageSize())
			return true
		}
	}
	switch {
	case e.Key() == tcell.KeyRune && e.Rune() == 'd':
		j.details = !j.details
	case j.details && e.Key() == tcell.KeyEsc:
		j.details = false
	case j.events != nil:
		if e.Key() == tcell.KeyEsc || e.Key() == tcell.KeyCtrlC {
			j.title = "Cancelling…"
			j.cancel()
		}
	case e.Key() == tcell.KeyEsc || e.Key() == tcell.KeyEnter:
		u.job = nil
	case e.Key() == tcell.KeyCtrlC || e.Rune() == 'q':
		return false
	}
	return true
}

func (u *ui) drawDetails(width int) {
	j := u.job
	u.header("Details")
	if j.width != width {
		j.width = width
		j.wrapped = j.wrapped[:0]
		j.rendered = 0
	}
	for _, line := range j.lines[j.rendered:] {
		j.wrapped = append(j.wrapped, strings.Split(runewidth.Wrap(line, width), "\n")...)
	}
	j.rendered = len(j.lines)
	page := u.pageSize()
	last := max(0, len(j.wrapped)-page)
	j.offset = min(j.offset, last)
	if j.follow {
		j.offset = last
	}
	for i, line := range j.wrapped[j.offset:min(len(j.wrapped), j.offset+page)] {
		u.text(2, 3+i, line, normal)
	}
	u.footer(tail(j.logPath, width), "↑↓ Scroll    Esc Back")
}

func (u *ui) meter(y, width, percent int, color tcell.Style) {
	length := width - 6
	filled := length * percent / 100
	u.text(2, y, strings.Repeat("█", filled), color)
	u.text(2+filled, y, strings.Repeat("░", length-filled), muted)
	u.text(2+length, y, fmt.Sprintf("  %3d%%", percent), color.Bold(true))
}

func (j *clipProgress) rate() string {
	speed, err := strconv.ParseFloat(strings.TrimSuffix(j.speed, "x"), 64)
	if err != nil || speed <= 0 {
		return ""
	}
	result := fmt.Sprintf("%.1f×", speed)
	if j.duration > 0 && j.percent < 100 {
		remaining := int(j.duration * float64(100-j.percent) / 100 / speed)
		result += fmt.Sprintf("   %d:%02d left", remaining/60, remaining%60)
	}
	return result
}

func (u *ui) drawStages(j *clipProgress, y, width int) {
	if j.resolving {
		u.text(2, y, "Resolve · X-OCN → ProRes", accent)
		return
	}
	if j.video.encoder == "" {
		return
	}
	decode, scale, encode := "CPU", "CPU", "CPU"
	if j.video.path == vtDecode || j.video.path == vtScale {
		decode = "VT"
	}
	if j.video.scalesOnMac() {
		scale = "VT"
	}
	if _, family, ok := strings.Cut(j.video.encoder, "_"); ok {
		encode = strings.ToUpper(family)
		if family == "videotoolbox" {
			encode = "VT"
		}
	}
	stages := []string{"Decode " + decode, "Scale " + scale}
	if j.filtered && j.video.scalesOnMac() {
		stages = append(stages, "Filter CPU")
	}
	stages = append(stages, choiceLabel(u.opts.codec)+" "+encode)
	if j.audio == "aac_at" {
		stages = append(stages, "AAC AT")
	} else if j.audio != "" {
		stages = append(stages, "AAC")
	}
	if len(strings.Join(stages, "   ")) > width {
		stages = []string{j.video.encoder}
		if j.audio != "" {
			stages = append(stages, j.audio)
		}
	}
	x := 2
	for i, stage := range stages {
		if i > 0 {
			u.text(x, y, " → ", muted)
			x += 3
		}
		style := accent
		if strings.HasSuffix(stage, "CPU") || stage == "AAC" {
			style = normal
		}
		u.text(x, y, stage, style)
		x += len(stage)
	}
}

func (u *ui) drawJob(width int) {
	j := u.job
	if j.details {
		u.drawDetails(width)
		return
	}
	_, height := u.screen.Size()
	u.header(j.title)
	keys := "d Details   Esc Cancel"
	if j.events == nil {
		keys = "d Details   Enter Back   q Quit"
	}
	u.footer("", keys)
	total := len(j.files)
	if total == 0 {
		if len(j.lines) > 0 && u.exitCode == 1 {
			u.text(2, 4, runewidth.Truncate(j.lines[0], width, "…"), warning)
		}
		return
	}
	done := j.converted + j.skipped + j.failed
	progress := done * 100
	active := make([]int, 0, len(j.active))
	for index, clip := range j.active {
		switch {
		case clip.resolving:
			progress += clip.percent / 2
		case clip.resolved:
			progress += 50 + clip.percent/2
		default:
			progress += clip.percent
		}
		active = append(active, index)
	}
	slices.Sort(active)
	batch := progress / total
	count := fmt.Sprintf("Batch  %d / %d", done, total)
	stats := fmt.Sprintf("✓ %d saved    ↷ %d skipped    ✕ %d failed", j.converted, j.skipped, j.failed)
	if len(count)+runewidth.StringWidth(stats)+2 > width {
		stats = fmt.Sprintf("✓ %d   ↷ %d   ✕ %d", j.converted, j.skipped, j.failed)
	}
	u.text(2, 4, count, normal.Bold(true))
	if len(count)+runewidth.StringWidth(stats) < width {
		u.text(2+width-runewidth.StringWidth(stats), 4, stats, normal)
	}
	u.meter(5, width, batch, accent)
	if height < 14 {
		u.text(2, 6, tail(filepath.Base(j.files[j.index]), width), normal)
		return
	}
	y := 7
	for _, index := range active {
		if y+2 >= height-2 {
			break
		}
		clip := j.active[index]
		rate := clip.rate()
		u.text(2, y, runewidth.Truncate(filepath.Base(j.files[index]), width-runewidth.StringWidth(rate)-1, "…"), normal.Bold(true))
		u.text(2+width-runewidth.StringWidth(rate), y, rate, success)
		u.meter(y+1, width, clip.percent, success)
		u.drawStages(clip, y+2, width)
		y += 4
	}
	if j.events == nil && u.exitCode == 1 && len(j.lines) > 0 {
		failure := j.failure
		if failure == "" {
			failure = j.lines[0]
		}
		u.text(2, y, tail(failure, width), warning)
		y += 2
	}
	if y < height-2 {
		u.text(2, y, strings.Repeat("─", width), muted)
	}
	y++
	rows := max(0, height-y-3)
	first := max(0, min(total-rows, j.index-rows/2))
	for i := first; i < min(total, first+rows); i++ {
		marker, style := "○", muted
		switch j.status[i] {
		case reading:
			marker, style = "▶", accent
		case saved:
			marker, style = "✓", success
		case rejected:
			marker, style = "✕", warning
		case kept:
			marker, style = "↷", normal
		case stopped:
			marker, style = "■", warning
		}
		u.text(2, y+i-first, marker+"  "+runewidth.Truncate(filepath.Base(j.files[i]), width-3, "…"), style)
	}
	u.text(2, height-2, "→ "+tail(u.opts.output, width-2), muted)
}
