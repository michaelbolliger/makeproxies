// SPDX-License-Identifier: GPL-3.0-or-later
package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Only the selected root and one plain date directory are valid parents.
// Recheck after creation and just before publication.
func (b *batch) checkDir(dir string) error {
	if b.rootKey == "" {
		return nil
	}
	if pathKey(b.dir) != b.rootKey {
		return errors.New("output directory changed")
	}
	if dir == b.dir {
		return nil
	}
	if filepath.Dir(dir) != b.dir {
		return errors.New("output outside selected folder")
	}
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("unsafe date folder: %s", dir)
	}
	return nil
}

func (b *batch) staging(dir string) (string, error) {
	if err := b.checkDir(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	if err := b.checkDir(dir); err != nil {
		return "", err
	}
	work, err := os.MkdirTemp(dir, ".makeproxies-")
	if err != nil {
		return "", err
	}
	temp := filepath.Join(work, "proxy.mp4")
	f, err := os.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		err = f.Close()
	}
	if err == nil && b.opts.overwrite != "overwrite" {
		link := filepath.Join(work, "link")
		if err = os.Link(temp, link); err != nil {
			err = fmt.Errorf("skip and rename require hard links, choose another output filesystem: %w", err)
		} else {
			err = os.Remove(link)
		}
	}
	if err != nil {
		os.Remove(temp)
		os.Remove(work)
		return "", err
	}
	return temp, nil
}

func frameTolerance(fps string) float64 {
	n, d, _ := strings.Cut(fps, "/")
	num, _ := strconv.ParseFloat(n, 64)
	den, _ := strconv.ParseFloat(d, 64)
	if den > 0 && num > 0 {
		return math.Max(0.005, 0.75*den/num)
	}
	return .05
}

func verifyProxy(o options, src, out clip) error {
	w, h := o.dimensions()
	v := out.video
	if v.Codec != o.codec || v.Width != w || v.Height != h || v.interlaced() {
		return fmt.Errorf("unexpected proxy format: %s %dx%d %s", v.Codec, v.Width, v.Height, v.FieldOrder)
	}
	n, err := strconv.Atoi(v.Frames)
	if err != nil || n < 1 || !(out.seconds > 0) || math.IsInf(out.seconds, 0) {
		return errors.New("empty or unreadable proxy")
	}
	expected := src.expectedFrames
	if expected == 0 {
		expected, _ = strconv.Atoi(src.video.Frames)
	}
	if expected > 0 && n != expected {
		return fmt.Errorf("incomplete proxy: got %d of %d frames", n, expected)
	}
	// Container duration can include longer audio tracks or a trailing edit.
	// Only compare video durations, never impose a constant rate on VFR.
	duration, _ := strconv.ParseFloat(src.video.Duration, 64)
	if duration > 0 && out.seconds+frameTolerance(src.video.FPS) < duration {
		return fmt.Errorf("short proxy: %.3fs of %.3fs", out.seconds, duration)
	}
	if len(src.audioCodecs) > 0 && (len(out.audioCodecs) != 1 || out.audioCodecs[0] != "aac") {
		return errors.New("missing AAC audio")
	}
	if src.timecode != "" && out.timecode != src.timecode {
		return fmt.Errorf("timecode mismatch: got %q, expected %q", out.timecode, src.timecode)
	}
	if src.xocn != "" && v.FPS != src.video.FPS {
		return errors.New("X-OCN edit rate mismatch")
	}
	return nil
}

func (b *batch) verifyAndPublish(ctx context.Context, job conversion, temp string) (string, bool, error) {
	info, err := os.Lstat(temp)
	if err != nil {
		return "", false, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return "", false, errors.New("missing or invalid temporary proxy")
	}
	out, err := probe(ctx, b.ffprobe, temp)
	if err != nil {
		return "", false, err
	}
	if err := verifyProxy(b.opts, job.media, out); err != nil {
		return "", false, err
	}
	now, err := os.Lstat(temp)
	if err != nil || !os.SameFile(info, now) || info.Size() != now.Size() || info.ModTime() != now.ModTime() {
		return "", false, errors.New("proxy changed during verification")
	}
	if ctx.Err() != nil {
		return "", false, ctx.Err()
	}
	return b.publish(job, temp)
}
