package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestVideoToolboxPlanning(t *testing.T) {
	o := options{codec: "h264", mode: "auto", noOverlays: true}
	c := clip{video: stream{Codec: "h264", Width: 1920, Height: 1080, PixelFormat: "yuv420p", SAR: "1:1"}}
	encoders := " V..... h264_videotoolbox"
	want := []pipeline{
		{"h264_videotoolbox", vtScale}, {"h264_videotoolbox", vtDecode}, {"h264_videotoolbox", softwareFilters},
		{"libx264", vtScale}, {"libx264", vtDecode}, {"libx264", softwareFilters},
	}
	if got := plans(o, c, "darwin", encoders, "scale_vt", "videotoolbox"); !reflect.DeepEqual(got, want) {
		t.Fatalf("pipelines = %#v, want %#v", got, want)
	}
	args := command(o, c, want[0], audioPipeline{}, "/source.mp4", "/proxy.mp4")
	joined := strings.Join(args, " ")
	for _, required := range []string{"-hwaccel videotoolbox -hwaccel_output_format videotoolbox_vld", "scale_vt=w=1280:h=720", "-allow_sw 0"} {
		if !strings.Contains(joined, required) {
			t.Errorf("missing %q in %s", required, joined)
		}
	}
	if strings.Contains(joined, "-pix_fmt yuv420p") || strings.Contains(joined, "hwdownload") {
		t.Fatalf("native pipeline requests software frames: %s", joined)
	}
	for _, incompatible := range []clip{
		{video: stream{Codec: "hevc", Width: 1080, Height: 1920, PixelFormat: "yuv420p10le"}},
		{video: stream{Codec: "h264", Width: 1440, Height: 1080, PixelFormat: "yuv420p", SAR: "4:3"}},
		{video: c.video, lut: "/look.cube"},
	} {
		o.mode = "hardware"
		if got := plans(o, incompatible, "darwin", encoders, "scale_vt", "videotoolbox"); len(got) != 0 {
			t.Errorf("strict mode accepted incompatible clip: %#v", incompatible)
		}
	}
}

func TestMacVideoStages(t *testing.T) {
	c := clip{video: stream{Codec: "hevc", Width: 3840, Height: 2160, PixelFormat: "yuv420p10le"}}
	o := options{codec: defaultCodec, mode: "auto", noOverlays: true}
	const encoders = "hevc_videotoolbox"
	const filters = "scale_vt hwupload hwdownload"
	args := func(p pipeline) string {
		return strings.Join(command(o, c, p, audioPipeline{}, "/clip.mp4", "/out.mp4"), " ")
	}
	candidates := plans(o, c, "darwin", encoders, filters, "videotoolbox")
	native := args(candidates[0])
	if !strings.Contains(native, "-c:v hevc_videotoolbox") || !strings.Contains(native, "-profile:v main") || strings.Contains(native, "hwdownload") {
		t.Fatalf("10-bit source: %s", native)
	}
	o.noOverlays = false
	c.lut = "/sony.cube"
	c.video.Width = 2880
	mixed := args(plans(o, c, "darwin", encoders, filters, "videotoolbox")[0])
	for _, part := range []string{"-hwaccel videotoolbox", "scale_vt=", "hwdownload,format=p010le", "pad=1280:720", "lut3d=", "drawtext=", "-c:v hevc_videotoolbox"} {
		if !strings.Contains(mixed, part) {
			t.Fatalf("missing %s in %s", part, mixed)
		}
	}
	if !strings.Contains(args(candidates[1]), "format=nv12,hwupload,scale_vt") {
		t.Fatalf("missing upload fallback: %v", candidates)
	}
	for _, tc := range []struct {
		encoders, filters, accel string
		want                     pipeline
	}{
		{encoders, "", "videotoolbox", pipeline{encoders, vtDecode}},
		{encoders, filters, "", pipeline{encoders, softwareFilters}},
		{"", filters, "videotoolbox", pipeline{"libx265", vtScale}},
		{"", "", "", pipeline{"libx265", softwareFilters}},
	} {
		got := plans(o, c, "darwin", tc.encoders, tc.filters, tc.accel)
		if got[0] != tc.want || got[len(got)-1] != (pipeline{encoder: "libx265"}) {
			t.Fatalf("got %v for %+v", got, tc)
		}
	}
	o.mode = "cpu"
	if got := plans(o, c, "darwin", encoders, filters, "videotoolbox"); len(got) != 1 || got[0] != (pipeline{encoder: "libx265"}) {
		t.Fatalf("CPU override: %v", got)
	}
}

func TestVideoToolboxRotation(t *testing.T) {
	var c clip
	if err := json.Unmarshal([]byte(`{"width":1920,"height":1080,"pix_fmt":"yuv420p","side_data_list":[{"rotation":90}]}`), &c.video); err != nil {
		t.Fatal(err)
	}
	o := options{codec: "hevc", mode: "auto", noOverlays: true}
	const encoder = "hevc_videotoolbox"
	got := plans(o, c, "darwin", encoder, "scale_vt transpose_vt hwdownload", "videotoolbox")
	line := strings.Join(command(o, c, got[0], audioPipeline{}, "/source.mp4", "/proxy.mp4"), " ")
	if !strings.Contains(line, "-display_rotation:V:0 0") || !strings.Contains(line, "transpose_vt=dir=cclock,scale_vt=") || !strings.Contains(line, "hwdownload,format=nv12") {
		t.Fatalf("portrait command: %s", line)
	}
	withoutTranspose := plans(o, c, "darwin", encoder, "scale_vt", "videotoolbox")
	if withoutTranspose[0].path != vtDecode {
		t.Fatalf("missing rotation fallback: %v", withoutTranspose)
	}
}

func TestAudioToolboxPlanning(t *testing.T) {
	c := clip{audioCodecs: []string{"pcm_s24le", "aac"}}
	o := options{codec: "h264", noOverlays: true}
	video := pipeline{encoder: "libx264"}
	const encoders = " A..... aac_at AAC (AudioToolbox)"
	const decoders = " A....D aac_at AAC (AudioToolbox)"
	audio := selectAudio("darwin", c.audioCodecs, encoders, decoders)
	args := command(o, c, video, audio, "/source.mp4", "/proxy.mp4")
	input := slices.Index(args, "-i")
	if input == -1 || !strings.Contains(strings.Join(args[:input], " "), "-c:a:1 aac_at") ||
		slices.Contains(args[:input], "-c:a:0") ||
		!strings.Contains(strings.Join(args[input:], " "), "-c:a aac_at") {
		t.Fatalf("unexpected AudioToolbox arguments: %q", args)
	}
	for _, fallback := range []audioPipeline{
		selectAudio("linux", c.audioCodecs, encoders, decoders),
		selectAudio("darwin", c.audioCodecs, "", ""),
	} {
		if fallback.encoder != "aac" || slices.Contains(fallback.decoders, "aac_at") {
			t.Errorf("unexpected fallback: %#v", fallback)
		}
	}
	videoOnly := command(o, clip{}, video, selectAudio("darwin", nil, encoders, decoders), "/source.mp4", "/proxy.mp4")
	if slices.Contains(videoOnly, "-c:a") {
		t.Fatalf("video-only clip has audio options: %q", videoOnly)
	}
}

func TestDestinationProtectsSourceAndBatch(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "clip.mp4")
	reserved := map[string]bool{pathKey(base): true}
	if _, _, err := destination(base, reserved, "overwrite"); err == nil {
		t.Fatal("overwrite accepted a protected path")
	}
	if got, skip, err := destination(base, reserved, "rename"); err != nil || skip || got != filepath.Join(dir, "clip-1.mp4") {
		t.Fatalf("rename = %q, %t, %v", got, skip, err)
	}
}

func mediaFixture(t *testing.T) (source, output, ffprobe string) {
	t.Helper()
	if testing.Short() {
		t.Skip("requires FFmpeg and FFprobe")
	}
	ffmpeg, err := tool("ffmpeg")
	if err != nil {
		t.Skip(err)
	}
	ffprobe, err = tool("ffprobe")
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	source = filepath.Join(dir, "source.mp4")
	output = filepath.Join(dir, "proxies")
	fixture := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25", "-f", "lavfi", "-i", "sine", "-t", "0.4", "-c:v", "libx264", "-c:a", "aac", source)
	if data, err := fixture.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v: %s", err, data)
	}
	return source, output, ffprobe
}

func TestCPUIntegration(t *testing.T) {
	source, output, ffprobe := mediaFixture(t)
	args := []string{"--input", source, "--output", output, "--cpu", "--no-overlays", "--log-dir", filepath.Dir(source)}
	var log bytes.Buffer
	ctx := context.Background()
	if code := run(ctx, append(slices.Clone(args), "--tui", "--dry-run"), strings.NewReader(""), &log, &log); code != 0 {
		t.Fatalf("dry run exited %d: %s", code, &log)
	}
	if !strings.Contains(log.String(), "libx265") {
		t.Fatalf("missing default HEVC command: %s", log.String())
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("dry run modified output directory: %v", err)
	}
	if code := run(ctx, args, strings.NewReader(""), &log, &log); code != 0 {
		t.Fatalf("conversion exited %d: %s", code, &log)
	}
	proxy, err := probe(ctx, ffprobe, filepath.Join(output, "source.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	if proxy.video.Codec != "hevc" || proxy.video.Width != 1280 || proxy.video.Height != 720 || proxy.video.PixelFormat != "yuv420p" || len(proxy.audioCodecs) != 1 || proxy.audioCodecs[0] != "aac" {
		t.Fatalf("unexpected proxy metadata: %#v", proxy)
	}
}

func plans(o options, c clip, platform, encoders, filters, accelerators string) []pipeline {
	f := features{encoders: listed(encoders), filters: listed(filters), accelerators: listed(accelerators)}
	return f.plans(o, c, platform)
}

func selectAudio(platform string, codecs []string, encoders, decoders string) audioPipeline {
	f := features{encoders: listed(encoders), decoders: listed(decoders)}
	return f.selectAudio(platform, codecs)
}
