// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func TestAdaptiveLimits(t *testing.T) {
	o := options{mode: "auto", size: "720p", noOverlays: true}
	for _, tc := range []struct {
		cores     int
		apple, hw bool
		want      int
	}{
		{12, true, true, 4}, {8, true, true, 2}, {12, false, true, 2}, {12, true, false, 1}, {2, true, true, 1},
	} {
		if jobs, cpu := jobLimits(o, tc.cores, tc.apple, tc.hw); jobs != tc.want || cpu != 1 {
			t.Fatalf("%+v: jobs=%d cpu=%d", tc, jobs, cpu)
		}
	}
	o.jobs = 4
	if jobs, cpu := jobLimits(o, 8, true, true); jobs != 4 || cpu != 1 {
		t.Fatal("unbounded fallbacks")
	}
	o.mode = "cpu"
	if jobs, cpu := jobLimits(o, 8, true, true); jobs != 4 || cpu != 2 {
		t.Fatal("unexpected CPU allocation")
	}
	u := testUI(t, t.TempDir())
	typeText(u, "jauto")
	press(u, tcell.KeyEnter)
	if u.opts.jobs != 0 || !strings.Contains(screenText(u), "Auto") {
		t.Fatal("cannot select auto")
	}
	if _, err := parseJobs("17"); err == nil {
		t.Fatal("unbounded job count")
	}
}

func TestRetryClassification(t *testing.T) {
	a := audioPipeline{encoder: "aac_at", decoders: []string{"aac_at"}}
	kind := classify("Failed setup for format videotoolbox_vld: hwaccel initialisation returned error\n[enc:aac_at @ 01] Could not open encoder before EOF")
	if kind != unsupportedDecode || a.fallback(kind) || a.encoder != "aac_at" {
		t.Fatal("video failure disabled audio")
	}
	if !a.fallback(classify("[enc:aac_at @ 01] AudioToolbox error")) || a.encoder != "aac" || a.decoders[0] != "aac_at" {
		t.Fatal("encoder fallback changed decoder")
	}
	if !a.fallback(classify("[dec:aac_at @ 01] decode failed")) || a.decoders != nil || a.fallback(audioDecode) {
		t.Fatal("decoder fallback loop")
	}
	for _, line := range []string{"No space left on device", "corrupt input packet", "[Parsed_lut3d_6 @ 0x01] Unexpected EOF"} {
		if classify(line) != terminalError {
			t.Errorf("retried %q", line)
		}
	}
}

func TestInterlacedPlans(t *testing.T) {
	o := options{codec: "hevc", mode: "auto", noOverlays: true, threads: 3}
	c := clip{video: stream{Width: 1920, Height: 1080, FieldOrder: "tt", PixelFormat: "yuv420p"}}
	line := func(p pipeline) string {
		return strings.Join(command(o, c, p, audioPipeline{}, "clip.mxf", "out.mp4"), " ")
	}
	vt := plans(o, c, "darwin", "hevc_videotoolbox", "scale_vt hwupload yadif_videotoolbox", "videotoolbox")
	if !strings.Contains(line(vt[0]), "yadif_videotoolbox=mode=send_frame,scale_vt") || !strings.Contains(line(vt[1]), "hwupload,yadif_videotoolbox") {
		t.Fatal(line(vt[0]))
	}
	fallback := plans(o, c, "darwin", "hevc_videotoolbox", "scale_vt hwupload", "videotoolbox")
	for _, p := range fallback {
		if p.scalesOnMac() || !strings.Contains(line(p), "yadif=mode=send_frame,scale=") {
			t.Fatalf("invalid fallback %s", line(p))
		}
	}
	cpu := line(fallback[len(fallback)-1])
	for _, opt := range []string{"-xerror", "-filter_complex_threads 3", "-threads:v 3", "pools=3", "-fps_mode passthrough"} {
		if !strings.Contains(cpu, opt) {
			t.Fatal(cpu)
		}
	}
}

func TestBoundedDiagnostics(t *testing.T) {
	var buf = prefixBuffer{limit: 12}
	if n, err := io.Copy(&buf, strings.NewReader(strings.Repeat("A", 10000))); err != nil || n != 10000 || !buf.exceeded || len(buf.String()) != 12 {
		t.Fatal("unbounded capture")
	}
	j := jobView{}
	j.appendText(strings.Repeat("old\n", maxLines*3) + strings.Repeat("x", maxLineBytes*3))
	if len(j.lines) > maxLines || len(j.partial) > maxLineBytes+3 {
		t.Fatal("unbounded history")
	}
	if cleanText([]byte("a\x1b[2Jb")) != "a [2Jb" {
		t.Fatal("raw terminal escape")
	}
}

func TestStallWatchdog(t *testing.T) {
	if os.Getenv("MP_STALL_CHILD") == "1" {
		time.Sleep(10 * time.Second)
		return
	}
	t.Setenv("MP_STALL_CHILD", "1")
	b := batch{ffmpeg: os.Args[0]}
	err := b.runFFmpeg(context.Background(), []string{"-test.run=^TestStallWatchdog$"}, conversion{}, io.Discard, 100*time.Millisecond)
	if !errors.Is(err, errStalled) {
		t.Fatalf("watchdog: %v", err)
	}
}

func TestDirectoryAndLogSafety(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	log, err := openLog(options{logDir: dir}, other)
	if err != nil {
		t.Fatal(err)
	}
	info, err := log.Stat()
	log.Close()
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		t.Fatal("log permissions")
	}
	date := filepath.Join(dir, "2026-12-25")
	if err := os.Symlink(other, date); err != nil {
		t.Skip(err)
	}
	b := batch{dir: dir, rootKey: pathKey(dir)}
	if err := b.checkDir(date); err == nil {
		t.Fatal("followed date symlink")
	}
	if _, err := openLog(options{logDir: date}, dir); err == nil {
		t.Fatal("followed log symlink")
	}
}

func TestVerifyProxy(t *testing.T) {
	src := clip{video: stream{Duration: "3", FPS: "30/1", Frames: "90"}, timecode: "01:02:03:04", audioCodecs: []string{"pcm_s24le"}}
	out := clip{video: stream{Codec: "hevc", Width: 1280, Height: 720, Frames: "90"}, seconds: 3, timecode: src.timecode, audioCodecs: []string{"aac"}}
	o := options{codec: "hevc"}
	if err := verifyProxy(o, src, out); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*clip){
		func(c *clip) { c.video.Frames = "89" }, func(c *clip) { c.seconds = 2 }, func(c *clip) { c.timecode = "" }, func(c *clip) { c.audioCodecs = nil }, func(c *clip) { c.video.Width = 640 },
	} {
		bad := out
		mutate(&bad)
		if err := verifyProxy(o, src, bad); err == nil {
			t.Fatal("accepted damaged proxy")
		}
	}
}

func TestTruncatedOverwrite(t *testing.T) {
	source, output, _ := mediaFixture(t)
	ffmpeg, err := tool("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(filepath.Dir(source), "broken.mp4")
	if data, err := exec.Command(ffmpeg, "-v", "error", "-i", source, "-c", "copy", "-movflags", "+faststart", broken).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, data)
	}
	info, err := os.Stat(broken)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(broken, info.Size()*2/3); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(output, 0700); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(output, "broken.mp4")
	if err := os.WriteFile(dest, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	var report bytes.Buffer
	args := []string{"--input", broken, "--cpu", "--overwrite", "overwrite", "--output", output, "--log-dir", filepath.Dir(source)}
	if code := run(context.Background(), args, nil, &report, &report); code != 1 || !strings.Contains(report.String(), "Failed 1") {
		t.Fatalf("truncated input accepted: %s", &report)
	}
	if data, err := os.ReadFile(dest); err != nil || string(data) != "existing" {
		t.Fatal("existing destination lost")
	}
	if entries, err := os.ReadDir(output); err != nil || len(entries) != 1 {
		t.Fatal("staging left behind")
	}
}

func TestLUTValidation(t *testing.T) {
	source, _, _ := mediaFixture(t)
	ffmpeg, err := tool("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	b := batch{ffmpeg: ffmpeg, luts: make(map[string]error)}
	ctx := context.Background()
	file := filepath.Join(filepath.Dir(source), "look 1.cube")
	if err := os.WriteFile(file, []byte("LUT_3D_SIZE 2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := b.validateLUT(ctx, file); err == nil {
		t.Fatal("accepted incomplete cube")
	}
	good := filepath.Join(filepath.Dir(source), "identity 2.cube")
	if err := os.WriteFile(good, []byte("LUT_3D_SIZE 2\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := b.validateLUT(ctx, good); err != nil {
		t.Fatal(err)
	}
	b.ffmpeg = ""
	if err := b.validateLUT(ctx, good); err != nil {
		t.Fatal("repeated validation")
	}
}

func TestAutomaticLUTInventory(t *testing.T) {
	dir := t.TempDir()
	if hasSonyLUT(dir) {
		t.Fatal("scanning for markers without installed LUTs")
	}
	path := filepath.Join(dir, sonyCine)
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if !hasSonyLUT(dir) {
		t.Fatal("missed installed LUT")
	}
	file := filepath.Join(dir, "video.mp4")
	if err := os.WriteFile(file, []byte("S-log3 S-Gamut3.Cine"), 0600); err != nil {
		t.Fatal(err)
	}
	b := batch{lutDir: dir}
	if got, err := b.findLUT(file); err != nil || got != path {
		t.Fatalf("automatic LUT %q: %v", got, err)
	}
}
