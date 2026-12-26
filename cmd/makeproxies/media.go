package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type stream struct {
	FieldOrder    string `json:"field_order"`
	Duration      string `json:"duration"`
	Rate          string `json:"r_frame_rate"`
	Frames        string `json:"nb_frames"`
	Type          string `json:"codec_type"`
	Codec         string `json:"codec_name"`
	PixelFormat   string `json:"pix_fmt"`
	SAR           string `json:"sample_aspect_ratio"`
	FPS           string `json:"avg_frame_rate"`
	Width, Height int
	Tags          map[string]string
	Disposition   struct {
		Attached int `json:"attached_pic"`
	}
	SideData []struct {
		Rotation float64
		Timecode string
	} `json:"side_data_list"`
}

type clip struct {
	xocn, videoInput       string
	expectedFrames         int
	video                  stream
	audioCodecs            []string
	timecode, created, lut string
	folderDate             string
	seconds                float64
}

// Prefer the camera's calendar day over a UTC timestamp near midnight.
// A modification date can guide sorting but must never replace creation_time
// in the proxy's metadata.
func embeddedDate(format, video map[string]string) string {
	for _, key := range []string{"com.apple.quicktime.creationdate", "original_creation_time", "creation_time", "date", "modification_date"} {
		for _, tags := range []map[string]string{format, video} {
			for name, value := range tags {
				if !strings.EqualFold(name, key) {
					continue
				}
				value = strings.TrimSpace(value)
				if len(value) < len(time.DateOnly) {
					continue
				}
				day, err := time.Parse(time.DateOnly, value[:len(time.DateOnly)])
				if err == nil && day.Year() > 0 {
					return day.Format(time.DateOnly)
				}
			}
		}
	}
	return ""
}

func localInput(path string) []string {
	format := "mov"
	if strings.EqualFold(filepath.Ext(path), ".mxf") {
		format = "mxf"
	}
	return []string{"-protocol_whitelist", "file", "-f", format}
}

var timecodePattern = regexp.MustCompile(`^[0-9]{2}:[0-5][0-9]:[0-5][0-9][:;][0-9]{2,3}$`)

func probe(ctx context.Context, ffprobe, path string) (clip, error) {
	args := []string{"-v", "error", "-show_streams", "-show_format", "-of", "json"}
	data, err := capture(ctx, 30*time.Second, 8<<20, ffprobe, append(args, append(localInput(path), path)...)...)
	var c clip
	if err != nil {
		return c, fmt.Errorf("ffprobe: %w", err)
	}
	var result struct {
		Streams []stream
		Format  struct {
			Tags     map[string]string
			Duration string
		}
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return c, err
	}
	for _, s := range result.Streams {
		if s.Type == "video" && s.Disposition.Attached == 0 && c.video.Type == "" {
			c.video = s
		}
		if s.Type == "audio" {
			c.audioCodecs = append(c.audioCodecs, s.Codec)
		}
	}
	if c.video.Type == "" {
		return c, fmt.Errorf("no video stream")
	}
	c.seconds, _ = strconv.ParseFloat(c.video.Duration, 64)
	if c.seconds <= 0 {
		c.seconds, _ = strconv.ParseFloat(result.Format.Duration, 64)
	}
	c.folderDate = embeddedDate(result.Format.Tags, c.video.Tags)
	c.created = result.Format.Tags["creation_time"]
	if c.created == "" {
		c.created = c.video.Tags["creation_time"]
	}
	candidates := []string{result.Format.Tags["timecode"]}
	for _, side := range c.video.SideData {
		candidates = append(candidates, side.Timecode)
	}
	for _, s := range result.Streams {
		candidates = append(candidates, s.Tags["timecode"])
	}
	for _, candidate := range candidates {
		if timecodePattern.MatchString(candidate) {
			c.timecode = candidate
			break
		}
	}
	if strings.EqualFold(filepath.Ext(path), ".mxf") {
		inspectSony(&c, path)
	}
	if c.xocn == "" && (c.video.Codec == "" || c.video.Codec == "unknown") {
		return c, fmt.Errorf("unrecognized video codec in %s", filepath.Base(path))
	}
	return c, nil
}

const (
	sonyCine  = "SL3SG3Ctos709.cube"
	sonyGamut = "SL3SG3tos709.cube"
)

func sonyLUT(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	const window = 5 * 1024 * 1024
	buf := make([]byte, min(info.Size(), int64(window)))
	var log3, cine, gamut bool
	scan := func(offset int64) {
		n, _ := f.ReadAt(buf, offset)
		data := buf[:n]
		// Marker names are ASCII. Avoid Unicode conversion of compressed video.
		for i, ch := range data {
			if ch >= 'A' && ch <= 'Z' {
				data[i] = ch + 32
			}
		}
		log3 = log3 || bytes.Contains(data, []byte("s-log3"))
		cine = cine || bytes.Contains(data, []byte("s-gamut3.cine")) || bytes.Contains(data, []byte("s-gamut3-cine"))
		gamut = gamut || bytes.Contains(data, []byte("s-gamut3"))
	}
	scan(0)
	if info.Size() > window {
		scan(max(int64(window-16), info.Size()-window))
	}
	if !log3 {
		return ""
	}
	if cine {
		return sonyCine
	}
	if gamut {
		return sonyGamut
	}
	return ""
}
