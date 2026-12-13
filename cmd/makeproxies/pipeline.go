package main

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

type videoPath int

const (
	softwareFilters videoPath = iota
	vtDecode
	vtScale
	vtUpload
)

type pipeline struct {
	encoder string
	path    videoPath
}

func (p pipeline) scalesOnMac() bool {
	return p.path == vtScale || p.path == vtUpload
}

func (p pipeline) direct(o options, c clip) bool {
	return p.scalesOnMac() && strings.HasSuffix(p.encoder, "_videotoolbox") &&
		o.noOverlays && c.lut == "" && fillsFrame(c.video)
}

func plans(o options, c clip, platform, encoders, filters, accelerators string) []pipeline {
	cpu := map[string]string{"h264": "libx264", "hevc": "libx265"}[o.codec]
	if o.mode == "cpu" {
		return []pipeline{{encoder: cpu}}
	}
	has := func(list, name string) bool {
		return slices.Contains(strings.Fields(list), name)
	}
	var candidates []pipeline
	if platform == "darwin" {
		vt := o.codec + "_videotoolbox"
		decode := has(accelerators, "videotoolbox")
		scale := decode && has(filters, "scale_vt")
		if rotation(c.video) != 0 && (transpose(c.video) == "" || !has(filters, "transpose_vt")) {
			scale = false
		}
		for _, encoder := range []string{vt, cpu} {
			if encoder == vt && !has(encoders, vt) {
				continue
			}
			full := pipeline{encoder, vtScale}
			if o.mode == "hardware" {
				if scale && full.direct(o, c) {
					return []pipeline{full}
				}
				return nil
			}
			if scale && (full.direct(o, c) || downloadFormat(c.video) != "") {
				candidates = append(candidates, full)
			}
			if scale && has(filters, "hwupload") {
				candidates = append(candidates, pipeline{encoder, vtUpload})
			}
			if decode {
				candidates = append(candidates, pipeline{encoder, vtDecode})
			}
			candidates = append(candidates, pipeline{encoder: encoder})
		}
		return candidates
	}
	if o.mode == "hardware" {
		return nil
	}
	families := map[string][]string{"windows": {"nvenc", "qsv", "amf"}, "linux": {"nvenc", "qsv"}}
	for _, family := range families[platform] {
		encoder := o.codec + "_" + family
		if has(encoders, encoder) {
			candidates = append(candidates, pipeline{encoder: encoder})
		}
	}
	return append(candidates, pipeline{encoder: cpu})
}

func rotation(v stream) int {
	for _, side := range v.SideData {
		if side.Rotation != 0 {
			if side.Rotation != float64(int(side.Rotation)) {
				return -1
			}
			return (int(side.Rotation)%360 + 360) % 360
		}
	}
	return 0
}

func transpose(v stream) string {
	switch rotation(v) {
	case 90:
		return "cclock"
	case 180:
		return "reversal"
	case 270:
		return "clock"
	default:
		return ""
	}
}

func fillsFrame(v stream) bool {
	if angle := rotation(v); angle == 90 || angle == 270 {
		v.Width, v.Height = v.Height, v.Width
	}
	return v.Width > 0 && v.Height > 0 && v.Width*9 == v.Height*16 &&
		(v.SAR == "" || v.SAR == "1:1" || v.SAR == "N/A")
}

func downloadFormat(v stream) string {
	switch v.PixelFormat {
	case "yuv420p", "yuvj420p", "nv12":
		return "nv12"
	case "yuv420p10le", "p010le":
		return "p010le"
	case "yuv422p10le", "p210le":
		return "p210le"
	case "yuv422p", "uyvy422":
		return "uyvy422"
	}
	return ""
}

type audioPipeline struct {
	encoder  string
	decoders []string
}

func selectAudio(platform string, codecs []string, encoders, decoders string) audioPipeline {
	audio := audioPipeline{encoder: "aac"}
	if platform != "darwin" || len(codecs) == 0 {
		return audio
	}
	if slices.Contains(strings.Fields(encoders), "aac_at") {
		audio.encoder = "aac_at"
	}
	available := strings.Fields(decoders)
	audio.decoders = make([]string, len(codecs))
	for i, codec := range codecs {
		decoder := codec + "_at"
		if slices.Contains(available, decoder) {
			audio.decoders[i] = decoder
		}
	}
	return audio
}

func filterValue(s string) string {
	escape := func(s, special string) string {
		var out strings.Builder
		for _, r := range s {
			if strings.ContainsRune(special, r) {
				out.WriteByte('\\')
			}
			out.WriteRune(r)
		}
		return out.String()
	}
	return escape(escape(s, "\\': \t\n\r"), "\\'[],; \t\n\r")
}

func command(o options, c clip, p pipeline, audio audioPipeline, source, destination string) []string {
	overwrite := "-y"
	if o.dry && o.overwrite != "overwrite" {
		overwrite = "-n"
	}
	args := []string{overwrite, "-hide_banner", "-loglevel", "error", "-nostdin"}
	switch p.path {
	case vtScale:
		args = append(args, "-hwaccel", "videotoolbox", "-hwaccel_output_format", "videotoolbox_vld")
	case vtUpload:
		args = append(args, "-init_hw_device", "videotoolbox=vt", "-filter_hw_device", "vt")
	case vtDecode:
		args = append(args, "-hwaccel", "videotoolbox")
	}
	// Clear the input display matrix when transpose_vt applies the rotation.
	if p.scalesOnMac() && transpose(c.video) != "" {
		args = append(args, "-display_rotation:V:0", "0")
	}
	for i, decoder := range audio.decoders {
		if decoder != "" {
			args = append(args, fmt.Sprintf("-c:a:%d", i), decoder)
		}
	}
	args = append(args, localInput(source)...)
	args = append(args, "-i", source)
	const fit = "w='max(2,trunc(min(1280,720*dar)/2)*2)':h='max(2,trunc(min(720,1280/dar)/2)*2)'"
	video := "scale=" + fit
	if p.scalesOnMac() {
		size := fit
		if fillsFrame(c.video) {
			size = "w=1280:h=720"
		}
		video = "scale_vt=" + size
		if direction := transpose(c.video); direction != "" {
			video = "transpose_vt=dir=" + direction + "," + video
		}
		format := downloadFormat(c.video)
		if p.path == vtUpload {
			video = "format=nv12,hwupload," + video
			format = "nv12"
		}
		if !p.direct(o, c) {
			video += ",hwdownload,format=" + format + ",format=yuv420p"
		}
	}
	if !p.direct(o, c) {
		video += ",setsar=1,pad=1280:720:(ow-iw)/2:(oh-ih)/2"
		if c.lut != "" {
			video += ",lut3d=file=" + filterValue(filepath.ToSlash(c.lut)) + ":interp=tetrahedral"
		}
		if !o.noOverlays {
			const style = ":fontsize=20:fontcolor=white:box=1:boxcolor=black@0.8:boxborderw=6:y=h-35"
			tc := "text=UNKNOWN"
			if c.timecode != "" {
				fps := c.video.FPS
				if fps == "" || strings.HasPrefix(fps, "0/") {
					fps = "25"
				}
				tc = "timecode=" + filterValue(c.timecode) + ":r=" + fps
			}
			name := strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
			video += ",drawtext=" + tc + ":x=20" + style +
				",drawtext=text=" + filterValue(name) + ":expansion=none:x=w-text_w-20" + style
		}
	}
	graph := "[0:V:0]" + video + "[v]"
	if len(c.audioCodecs) > 0 {
		graph += ";"
		for i := range c.audioCodecs {
			graph += fmt.Sprintf("[0:a:%d]", i)
		}
		graph += fmt.Sprintf("amix=inputs=%d:dropout_transition=0,aformat=channel_layouts=mono[a]", len(c.audioCodecs))
	}
	args = append(args, "-filter_complex", graph, "-map", "[v]")
	if len(c.audioCodecs) > 0 {
		args = append(args, "-map", "[a]", "-c:a", audio.encoder, "-b:a", "192k", "-ac", "2")
	}
	args = append(args, "-c:v", p.encoder)
	switch {
	case strings.HasSuffix(p.encoder, "_videotoolbox"):
		args = append(args, "-allow_sw", "0", "-b:v", "4M")
		if o.codec == "hevc" {
			args = append(args, "-profile:v", "main")
		}
	case strings.HasSuffix(p.encoder, "_nvenc"):
		args = append(args, "-preset", "p4", "-cq", "28")
	case strings.HasSuffix(p.encoder, "_qsv"):
		args = append(args, "-global_quality", "28")
	case strings.HasSuffix(p.encoder, "_amf"):
		args = append(args, "-b:v", "4M")
	default:
		args = append(args, "-preset", "fast", "-crf", "23")
		if p.encoder == "libx265" {
			args = append(args, "-x265-params", "log-level=error")
		}
	}
	if p.direct(o, c) {
		args = append(args, "-pix_fmt", "videotoolbox_vld")
	} else {
		args = append(args, "-pix_fmt", "yuv420p")
	}
	if o.codec == "hevc" {
		args = append(args, "-tag:v", "hvc1")
	}
	args = append(args, "-progress", "pipe:1", "-nostats", "-map_metadata", "-1")
	if c.timecode != "" {
		args = append(args, "-timecode", c.timecode, "-metadata", "timecode="+c.timecode)
	}
	if c.created != "" {
		args = append(args, "-metadata", "creation_time="+c.created, "-metadata", "original_creation_time="+c.created)
	}
	return append(args, "-movflags", "+faststart+use_metadata_tags", destination)
}

func displayCommand(binary string, args []string) string {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	prefix := ""
	if runtime.GOOS == "windows" {
		quote = func(s string) string {
			return "'" + strings.NewReplacer("'", "''", "‘", "‘‘", "’", "’’", "‚", "‚‚", "‛", "‛‛").Replace(s) + "'"
		}
		prefix = "& "
	}
	result := []string{quote(binary)}
	for _, arg := range args {
		result = append(result, quote(arg))
	}
	return prefix + strings.Join(result, " ")
}

func progress(line string, total float64) (int, bool) {
	value, ok := strings.CutPrefix(line, "out_time_us=")
	if !ok || total <= 0 {
		return 0, false
	}
	us, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, false
	}
	return min(99, max(0, int(float64(us)/1e4/total))), true
}
