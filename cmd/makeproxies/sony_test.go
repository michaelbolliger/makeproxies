// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestProxySettings(t *testing.T) {
	for _, args := range [][]string{{"--resolution", "4k"}, {"--x-ocn", "invalid"}} {
		if code := run(context.Background(), args, nil, io.Discard, io.Discard); code != 2 {
			t.Errorf("%v exited %d", args, code)
		}
	}
	u := testUI(t, t.TempDir())
	typeText(u, "sx")
	if u.opts.size != "1080p" || u.opts.xocn != "resolve" || !strings.Contains(screenText(u), "1080p") {
		t.Fatal("resolution or Resolve selection failed")
	}
	press(u, tcell.KeyRight)
	if u.opts.xocn != "s03" {
		t.Fatal("S03 not selected")
	}
	for _, height := range []int{24, 26, 28, 30} {
		u.screen.(tcell.SimulationScreen).SetSize(80, height)
		press(u, tcell.KeyEnd)
		if !strings.Contains(screenText(u), "Start batch") {
			t.Errorf("run row missing at height %d", height)
		}
	}
	u.focus = sourceField
	if !u.allowedFile("C001.MOV") {
		t.Fatal("MOV not selectable")
	}
}

func TestFullHDPlans(t *testing.T) {
	o := options{size: "1080p", codec: "hevc", noOverlays: true}
	c := clip{video: stream{Width: 3840, Height: 2160, PixelFormat: "yuv420p10le"}}
	for _, p := range plans(o, c, "darwin", "hevc_videotoolbox", "scale_vt hwupload hwdownload", "videotoolbox") {
		line := strings.Join(command(o, c, p, audioPipeline{}, "in.mp4", "out.mp4"), " ")
		if !strings.Contains(line, "1920") || !strings.Contains(line, "1080") || strings.Contains(line, "1280") {
			t.Errorf("bad scale: %s", line)
		}
		if !p.direct(o, c) && !strings.Contains(line, "pad=1920:1080") {
			t.Errorf("bad padding: %s", line)
		}
		if p.direct(o, c) && (!strings.Contains(line, "scale_vt=w=1920:h=1080") || !strings.Contains(line, "-b:v 8M")) {
			t.Errorf("bad native path: %s", line)
		}
	}
}

func TestSonyMetadataAndRawPlan(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "clip.mxf")
	for _, variant := range []string{"LT", "C1", "C2"} {
		codec := "X-OCN_H_" + variant + "_5K_3:2"
		xml := "<Duration value=\"384\"/><CreationDate value=\"2026-04-03T01:53:06+09:00\"/><VideoFrame videoCodec=\"" + codec + "\"/>"
		if err := os.WriteFile(file, []byte(xml), 0600); err != nil {
			t.Fatal(err)
		}
		c := clip{video: stream{Rate: "24000/1001"}, audioCodecs: []string{"pcm_s24le", "pcm_s24le"}, folderDate: "2026-04-02"}
		inspectSony(&c, file)
		if c.xocn != codec || c.folderDate != "2026-04-03" || c.expectedFrames != 384 {
			t.Fatalf("bad Sony metadata %+v", c)
		}
		var report bytes.Buffer
		b := batch{opts: options{size: "1080p", dry: true, mode: "auto", xocn: "off"}, out: testBatchWriter(&report)}
		if err := b.planRaw(context.Background(), &c, file); err == nil {
			t.Fatal("unexpected automatic RAW decoding")
		}
		b.opts.xocn = "resolve"
		if err := b.planRaw(context.Background(), &c, file); err != nil {
			t.Fatal(err)
		}
		line := strings.Join(command(b.opts, c, pipeline{encoder: "libx264"}, audioPipeline{encoder: "aac"}, file, "out.mp4"), " ")
		for _, want := range []string{"-f mov -i <temporary>/video.mov", "-f mxf -i " + file, "[1:a:0][1:a:1]amix", "pad=1920:1080"} {
			if !strings.Contains(line, want) {
				t.Errorf("missing %q in %s", want, line)
			}
		}
	}
	if resolveRate("60000/1001") != "59.94" || resolveRate("0/0") != "" {
		t.Fatal("bad edit rate")
	}
}

func testBatchWriter(w io.Writer) batchWriter {
	return batchWriter{mu: new(sync.Mutex), stream: w, logger: log.New(io.Discard, "", 0)}
}

func TestCameraProxyPair(t *testing.T) {
	source, output, ffprobe := mediaFixture(t)
	dir := filepath.Dir(source)
	file := filepath.Join(dir, "A001.MXF")
	side := filepath.Join(dir, "Sub", "A001S03.mp4")
	if err := os.Mkdir(filepath.Dir(side), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("<VideoFrame videoCodec=\"X-OCN_H_C2\"/>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(source, side); err != nil {
		t.Fatal(err)
	}
	b := batch{opts: options{xocn: "s03", size: "1080p", codec: "h264", noOverlays: true}, reserved: map[string]bool{}, ffprobe: ffprobe, out: testBatchWriter(io.Discard)}
	if got := b.reserveSources([]string{side, file}); len(got) != 1 || got[0] != file || !b.reserved[pathKey(side)] {
		t.Fatalf("pairing: %v", got)
	}
	ctx := context.Background()
	c := clip{xocn: "X-OCN_H_C2", video: stream{Rate: "25/1"}, expectedFrames: 11, audioCodecs: []string{"aac"}}
	if err := b.planRaw(ctx, &c, file); err == nil {
		t.Fatal("accepted mismatched proxy")
	}
	c.expectedFrames = 10
	if err := b.planRaw(ctx, &c, file); err != nil {
		t.Fatal(err)
	}
	ffmpeg, err := tool("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	// Exercise separate video and audio inputs with generated, decodable media.
	args := command(b.opts, c, pipeline{encoder: "libx264"}, audioPipeline{encoder: "aac"}, source, output+".mp4")
	if data, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	result, err := probe(ctx, ffprobe, output+".mp4")
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyProxy(b.opts, c, result); err != nil {
		t.Fatal(err)
	}
	c.expectedFrames++
	if err := verifyProxy(b.opts, c, result); err == nil {
		t.Fatal("accepted incomplete proxy")
	}
}

func TestSonyMarkerWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clip.MOV")
	data := make([]byte, 11<<20)
	copy(data, "S-LoG3")
	copy(data[len(data)-15:], "S-GAMUT3-CINE")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got := sonyLUT(path); got != "SL3SG3Ctos709.cube" {
		t.Fatalf("marker result: %q", got)
	}
}

// Explicitly opt in on a workstation with idle Resolve Studio. CI never
// needs camera originals or a running editor.
func TestResolveOriginal(t *testing.T) {
	source := os.Getenv("MAKEPROXIES_TEST_XOCN")
	if testing.Short() || source == "" {
		t.Skip("requires MAKEPROXIES_TEST_XOCN and Resolve Studio")
	}
	ffprobe, err := tool("ffprobe")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	c, err := probe(ctx, ffprobe, source)
	if err != nil || c.xocn == "" {
		t.Fatalf("expected an X-OCN original: %v", err)
	}
	dir := t.TempDir()
	output := filepath.Join(dir, "out")
	args := []string{"--input", source, "--output", output, "--log-dir", dir, "--x-ocn", "resolve", "--resolution", "1080p", "--no-overlays"}
	var report bytes.Buffer
	if run(ctx, append(args, "--dry-run"), nil, &report, &report) != 0 || !strings.Contains(report.String(), "<temporary>/video.mov") {
		t.Fatal(report.String())
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("dry run created output")
	}
	if run(ctx, args, nil, &report, &report) != 0 || !strings.Contains(report.String(), "Converted 1") {
		t.Fatal(report.String())
	}
}
