package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func testUI(t *testing.T, dir string) *ui {
	t.Helper()
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	screen.SetSize(80, 24)
	u := &ui{screen: screen, opts: options{
		input: dir, output: dir, logDir: filepath.Join(dir, "test-logs"), jobs: 1, size: defaultSize, xocn: "off", codec: defaultCodec, mode: "auto", overwrite: "skip",
	}}
	t.Cleanup(func() {
		u.stop()
		screen.Fini()
	})
	u.draw()
	return u
}

func press(u *ui, keys ...tcell.Key) {
	for _, key := range keys {
		u.handle(context.Background(), tcell.NewEventKey(key, 0, tcell.ModNone))
		u.draw()
	}
}

func typeText(u *ui, value string) {
	for _, r := range value {
		u.handle(context.Background(), tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone))
	}
	u.draw()
}

func completeJob(t *testing.T, u *ui) string {
	t.Helper()
	timeout := time.After(30 * time.Second)
	for u.job.events != nil {
		select {
		case msg := <-u.job.events:
			u.updateJob(msg)
			u.draw()
		case <-timeout:
			t.Fatal("conversion timed out")
		}
	}
	return strings.Join(u.job.lines, "\n")
}

func TestBrowserAndOptions(t *testing.T) {
	dir := t.TempDir()
	card := filepath.Join(dir, "Camera A")
	if err := os.Mkdir(card, 0755); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"A001.MXF", "A002.mp4", "look.CUBE", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(card, file), nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	u := testUI(t, dir)
	press(u, tcell.KeyEnter, tcell.KeyEnd, tcell.KeyEnter)
	if u.picker.dir != card || !slices.Equal(u.picker.items, []string{"Use this folder", "../", "A001.MXF", "A002.mp4"}) {
		t.Fatalf("unexpected browser: %+v", u.picker)
	}
	press(u, tcell.KeyEnter)
	typeText(u, "21")
	press(u, tcell.KeyEnd, tcell.KeyEnter)
	if u.opts.input != filepath.Join(card, "A002.mp4") || u.opts.root != "" {
		t.Fatalf("clip selection should disable recursion: %+v", u.opts)
	}
	typeText(u, "2")
	if u.notice == "" || u.opts.root != "" {
		t.Fatal("enabled recursion for a file")
	}
	typeText(u, "3")
	press(u, tcell.KeyEnd, tcell.KeyEnter)
	if len(u.picker.items) != 2 {
		t.Fatal("output browser should only show folders")
	}
	press(u, tcell.KeyEsc)
	if u.opts.output != dir {
		t.Fatal("cancel changed the destination")
	}
	typeText(u, "8lg"+card)
	press(u, tcell.KeyEnter, tcell.KeyEnd, tcell.KeyEnter)
	if u.opts.noLUT || u.opts.lutFile != filepath.Join(card, "look.CUBE") {
		t.Fatalf("LUT selection: %+v", u.opts)
	}
	typeText(u, "l")
	press(u, tcell.KeyEnter)
	typeText(u, "46790_Édit")
	press(u, tcell.KeyLeft, tcell.KeyDelete, tcell.KeyEnter)
	if u.opts.lutFile != "" || u.opts.codec != "h264" || u.opts.overwrite != "rename" || !u.opts.sort || !u.opts.noOverlays || u.opts.suffix != "_Édi" {
		t.Fatalf("unexpected settings: %+v", u.opts)
	}
}

func TestTerminalEventLoop(t *testing.T) {
	u := testUI(t, t.TempDir())
	screen := u.screen.(tcell.SimulationScreen)
	screen.SetSize(48, 12)
	screen.InjectKey(tcell.KeyEnd, 0, tcell.ModNone)
	screen.InjectKey(tcell.KeyHome, 0, tcell.ModNone)
	screen.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	screen.InjectKey(tcell.KeyEsc, 0, tcell.ModNone)
	screen.InjectKey(tcell.KeyRune, '4', tcell.ModNone)
	screen.InjectKey(tcell.KeyRune, 'q', tcell.ModNone)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if code := u.loop(ctx); code != 0 || u.opts.codec != "h264" || u.picker != nil {
		t.Fatalf("keyboard navigation failed: exit %d, %+v", code, u.opts)
	}
}

func screenText(u *ui) string {
	var text strings.Builder
	width, height := u.screen.Size()
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			r, _, _, _ := u.screen.GetContent(x, y)
			text.WriteRune(r)
		}
		text.WriteByte('\n')
	}
	return text.String()
}

func TestVisualProgressAndCancellation(t *testing.T) {
	u := testUI(t, t.TempDir())
	typeText(u, "p")
	if u.job != nil || strings.Contains(screenText(u), "Preview") {
		t.Fatal("obsolete preview action available")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u.job = &jobView{events: make(jobWriter), cancel: cancel}
	u.updateJob(jobEvent{files: []string{"first.mp4", "second.mxf", "third.mp4"}})
	u.updateJob(jobEvent{index: 0, status: saved})
	u.updateJob(jobEvent{index: 1, status: reading})
	u.updateJob(jobEvent{index: 1, video: pipeline{"hevc_videotoolbox", vtScale}, audio: "aac_at", duration: 120})
	u.updateJob(jobEvent{index: 1, progress: 50, speed: "2x"})
	u.updateJob(jobEvent{text: "FFmpeg diagnostics\n"})
	u.draw()
	view := screenText(u)
	for _, want := range []string{"50%", "✓  first.mp4", "▶  second.mxf", "○  third.mp4", "0:30 left", "Decode VT", "Scale VT", "HEVC VT", "AAC AT", "█"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q in %s", want, view)
		}
	}
	if strings.Contains(view, "diagnostics") {
		t.Fatal("logs visible by default")
	}
	typeText(u, "d")
	if !strings.Contains(screenText(u), "FFmpeg diagnostics") {
		t.Fatal("details unavailable")
	}
	press(u, tcell.KeyEsc, tcell.KeyEsc)
	cancelled := ctx.Err() != nil
	u.updateJob(jobEvent{done: true, code: 130})
	if !cancelled || u.job.title != "Cancelled" || u.job.status[1] != stopped {
		t.Fatal("Esc did not cancel the job")
	}
}

func TestTUIConversion(t *testing.T) {
	source, output, ffprobe := mediaFixture(t)
	modified := time.Date(2023, 11, 5, 14, 30, 0, 0, time.Local)
	if err := os.Chtimes(source, modified, modified); err != nil {
		t.Fatal(err)
	}
	u := testUI(t, filepath.Dir(source))
	press(u, tcell.KeyEnter, tcell.KeyEnd, tcell.KeyEnter)
	typeText(u, "3nproxies")
	press(u, tcell.KeyEnter)
	typeText(u, "5")
	if u.opts.mode != "cpu" {
		typeText(u, "5")
	}
	typeText(u, "70_Proxy")
	press(u, tcell.KeyEnter)
	typeText(u, "s49r")
	report := completeJob(t, u)
	if u.exitCode != 0 || !strings.Contains(report, "Converted 1") {
		t.Fatalf("run failed: %s", report)
	}
	proxy, err := probe(context.Background(), ffprobe, filepath.Join(output, "2023-11-05", "source_Proxy.mp4"))
	if err != nil || proxy.video.Codec != "h264" || proxy.video.Width != 1920 || proxy.video.Height != 1080 {
		t.Fatalf("unexpected proxy: %+v, %v", proxy, err)
	}
	press(u, tcell.KeyEnter)
	if u.job != nil || u.opts.input != source || u.opts.output != output {
		t.Fatalf("settings lost: %+v", u.opts)
	}
	typeText(u, "r")
	if report := completeJob(t, u); !strings.Contains(report, "Skipped 1") {
		t.Fatalf("expected existing destination to be skipped: %s", report)
	}
}
