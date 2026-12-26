// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmbeddedDate(t *testing.T) {
	type tags = map[string]string
	for _, tc := range []struct {
		name          string
		format, video tags
		want          string
	}{
		{"camera midnight", tags{
			"com.apple.quicktime.creationdate": "2025-01-18T00:03:22+0100",
			"creation_time":                    "2025-01-17T23:03:22Z",
		}, nil, "2025-01-18"},
		{"original", tags{"original_creation_time": "2020-02-29", "creation_time": "2022-04-03"}, nil, "2020-02-29"},
		{"format", tags{"creation_time": "2024-02-29T15:00:00Z"}, tags{"creation_time": "2024-03-01"}, "2024-02-29"},
		{"video", tags{"creation_time": "2023-02-29", "modification_date": "2024-05-19"}, tags{"creation_time": "2023-02-28"}, "2023-02-28"},
		{"date tag", tags{"DATE": " 2021-11-02 "}, nil, "2021-11-02"},
		{"invalid", tags{"creation_time": "0000-00-00", "date": "2024"}, tags{"creation_time": "../../file"}, ""},
		{"missing", nil, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := embeddedDate(tc.format, tc.video); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMXFDateFolders(t *testing.T) {
	source, output, ffprobe := mediaFixture(t)
	ffmpeg, err := tool("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	mxf := filepath.Join(filepath.Dir(source), "camera.mxf")
	cmd := exec.Command(ffmpeg, "-v", "error", "-i", source, "-an", "-c:v", "mpeg2video",
		"-metadata", "creation_time=2024-11-17T09:00:00Z", mxf)
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("MXF fixture: %v: %s", err, data)
	}
	ctx := context.Background()
	args := []string{"--input", mxf, "--output", output, "--sort-by-date", "--cpu", "--codec", "h264", "--no-overlays", "--log-dir", filepath.Dir(source)}
	want := filepath.Join(output, "2024-11-17", "camera.mp4")
	var report bytes.Buffer
	if code := run(ctx, append(args, "--dry-run"), nil, &report, &report); code != 0 || !strings.Contains(report.String(), want) {
		t.Fatalf("expected dry run to plan %s: %s", want, &report)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("dry run touched the output directory: %v", err)
	}
	report.Reset()
	if code := run(ctx, args, nil, &report, &report); code != 0 {
		t.Fatalf("conversion failed: %s", &report)
	}
	if _, err := probe(ctx, ffprobe, want); err != nil {
		t.Fatalf("expected playable proxy in date folder: %v", err)
	}
}
