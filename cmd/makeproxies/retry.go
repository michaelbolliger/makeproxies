// SPDX-License-Identifier: GPL-3.0-or-later
package main

import "strings"

type decodeKey struct {
	codec, pixels, fieldOrder string
	width, height             int
}

type failureKind int

const (
	retryVideo failureKind = iota
	unsupportedDecode
	audioDecode
	audioEncode
	terminalError
)

func softwareEncoder(name string) bool { return name == "libx264" || name == "libx265" }

// A failed video graph can cause every encoder to report "before EOF".
// Classify the earliest relevant stage, ignoring those shutdown messages.
func classify(diagnostic string) failureKind {
	text := strings.ToLower(diagnostic)
	for _, fatal := range []string{"no space left", "permission denied", "read-only file system", "disk quota exceeded", "corrupt input packet", "invalid nal unit", "error opening input", "no such file or directory", "parsed_lut3d", "error writing trailer", "error writing packet"} {
		if strings.Contains(text, fatal) {
			return terminalError
		}
	}
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.Contains(line, "failed setup for format videotoolbox_vld"), strings.Contains(line, "no device available for decoder"):
			return unsupportedDecode
		case strings.Contains(line, "before eof"), strings.Contains(line, "terminating thread"), strings.Contains(line, "task finished with error"):
			continue
		case strings.Contains(line, "[dec:") && strings.Contains(line, "_at @"):
			return audioDecode
		case strings.Contains(line, "[enc:aac_at "), strings.Contains(line, "[aac_at @"), strings.Contains(line, "audiotoolbox error"):
			return audioEncode
		case strings.Contains(line, "[vost#"), strings.Contains(line, "[vist#"), strings.Contains(line, "videotoolbox"), strings.Contains(line, "[parsed_scale"), strings.Contains(line, "[fc#"):
			return retryVideo
		}
	}
	return retryVideo
}

func (a *audioPipeline) fallback(kind failureKind) bool {
	switch kind {
	case audioEncode:
		if a.encoder == "aac_at" {
			a.encoder = "aac"
			return true
		}
	case audioDecode:
		for _, decoder := range a.decoders {
			if decoder != "" {
				a.decoders = nil
				return true
			}
		}
	}
	return false
}
