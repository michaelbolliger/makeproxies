// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func TestParallelBatch(t *testing.T) {
	source, output, ffprobe := mediaFixture(t)
	root := filepath.Dir(source)
	for _, name := range []string{"card1", "card2"} {
		folder := filepath.Join(root, name)
		if err := os.Mkdir(folder, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(source, filepath.Join(folder, "source.mp4")); err != nil {
			t.Fatal(err)
		}
	}
	logDir := filepath.Join(root, "reports")
	args := []string{"-j", "2", "--root-input", root, "--output", output, "--log-dir", logDir, "--codec", "h264", "--cpu", "--no-overlays", "--overwrite", "rename", "--verbose"}
	var report bytes.Buffer
	ctx := context.Background()
	if code := run(ctx, args, nil, &report, &report); code != 0 || !strings.Contains(report.String(), "Converted 3") {
		t.Fatalf("parallel batch exited %d: %s", code, report.String())
	}
	for _, file := range []string{"source.mp4", "source-1.mp4", "source-2.mp4"} {
		if _, err := probe(ctx, ffprobe, filepath.Join(output, file)); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
	logPath := filepath.Join(logDir, logName)
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Jobs: 2", "Metadata for", "FFmpeg command:", "source-2.mp4", "Converted 3"} {
		if !bytes.Contains(data, []byte(want)) {
			t.Errorf("missing %q in log", want)
		}
	}
	report.Reset()
	if code := run(ctx, []string{"--jobs", "2", "--root-input", root, "--output", output, "--log-dir", logDir}, nil, &report, &report); code != 0 || !strings.Contains(report.String(), "Skipped 3") {
		t.Fatalf("rerun exited %d: %s", code, report.String())
	}
	updated, err := os.ReadFile(logPath)
	if err != nil || !bytes.HasPrefix(updated, data) || !bytes.Contains(updated, []byte("Skipped 3")) {
		t.Fatalf("custom log was not appended: %v", err)
	}
}

func TestLateCollisionRespectsReservations(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "clip.mp4")
	temp := filepath.Join(dir, "temporary")
	if err := os.WriteFile(temp, []byte("proxy"), 0600); err != nil {
		t.Fatal(err)
	}
	job := conversion{path: base, base: base, key: pathKey(base)}
	b := batch{opts: options{overwrite: "rename"}, reserved: map[string]bool{
		job.key: true, pathKey(filepath.Join(dir, "clip-1.mp4")): true,
	}}
	if err := os.WriteFile(base, []byte("external"), 0600); err != nil {
		t.Fatal(err)
	}
	got, skip, err := b.publish(job, temp)
	if err != nil || skip || got != filepath.Join(dir, "clip-2.mp4") {
		t.Fatalf("rename: %s, %v, %v", got, skip, err)
	}
	b.opts.overwrite = "skip"
	if _, skip, err := b.publish(job, temp); err != nil || !skip {
		t.Fatalf("skip: %v, %v", skip, err)
	}
	if data, err := os.ReadFile(base); err != nil || string(data) != "external" {
		t.Fatalf("external file changed: %v", err)
	}
}

func TestBatchFlagsAndDryRunLogs(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "output")
	for _, args := range [][]string{{"--jobs", "0"}, {"-j", "-1"}, {"--clear-all-logs", "-n"}, {"--output", output, "--dry-run", "--log-dir", filepath.Join(output, "logs")}} {
		if code := run(context.Background(), args, nil, io.Discard, io.Discard); code == 0 {
			t.Errorf("accepted %v", args)
		}
	}
	logs := filepath.Join(dir, "logs")
	args := []string{"--input", dir, "--log-dir", logs, "--output", output, "--dry-run"}
	if code := run(context.Background(), args, nil, io.Discard, io.Discard); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if data, err := os.ReadFile(filepath.Join(logs, logName)); err != nil || !bytes.Contains(data, []byte("Dry run: true")) {
		t.Fatalf("dry-run log missing: %v", err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("dry-run created output: %v", err)
	}
}

func TestLogRetentionAndClear(t *testing.T) {
	root := t.TempDir()
	create := func(dir, name string) string {
		t.Helper()
		path := filepath.Join(root, dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	expired := create("20250101_000000", logName)
	other := create("20250101_000000", "other.txt")
	recent := create("20260101_010101_12345", logName)
	custom := create("custom", logName)
	old := time.Now().Add(-15 * 24 * time.Hour)
	if err := os.Chtimes(expired, old, old); err != nil {
		t.Fatal(err)
	}
	if err := cleanLogs(root, time.Now().Add(-14*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Fatalf("expired log still exists: %v", err)
	}
	if _, err := os.Stat(recent); err != nil {
		t.Fatal(err)
	}
	if err := cleanLogs(root, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(recent); !os.IsNotExist(err) {
		t.Fatalf("clear failed: %v", err)
	}
	for _, path := range []string{other, custom} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("unrelated file removed: %v", err)
		}
	}
}

func TestBatchSettingsAndProgress(t *testing.T) {
	dir := t.TempDir()
	u := testUI(t, dir)
	typeText(u, "j2")
	press(u, tcell.KeyEnter)
	typeText(u, "vgg"+dir)
	press(u, tcell.KeyEnter, tcell.KeyEnter)
	if u.opts.jobs != 2 || !u.opts.verbose || u.opts.logDir != dir {
		t.Fatalf("unexpected settings: %+v", u.opts)
	}
	typeText(u, "ga")
	typeText(u, "c")
	if !u.confirmClear || u.opts.logDir != "" {
		t.Fatal("expected clear prompt and automatic logging")
	}
	press(u, tcell.KeyEsc)
	if u.confirmClear {
		t.Fatal("clear prompt left open")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u.job = &jobView{events: make(jobWriter), cancel: cancel}
	u.updateJob(jobEvent{files: []string{"first.mp4", "second.mp4"}})
	for i := range 2 {
		u.updateJob(jobEvent{index: i, status: reading})
		u.updateJob(jobEvent{index: i, video: pipeline{encoder: "libx265"}})
	}
	u.updateJob(jobEvent{index: 1, progress: 80})
	u.updateJob(jobEvent{index: 0, progress: 40})
	u.draw()
	view := screenText(u)
	for _, part := range []string{"40%", "80%", "60%"} {
		if !strings.Contains(view, part) {
			t.Fatalf("missing %s in %s", part, view)
		}
	}
	press(u, tcell.KeyEsc)
	cancelled := ctx.Err() != nil
	u.updateJob(jobEvent{done: true, code: 130})
	if !cancelled || u.job.status[0] != stopped || u.job.status[1] != stopped {
		t.Fatal("cancellation left active jobs")
	}
}
