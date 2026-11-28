"""Source-media probing and Sony colour-profile detection."""

import json
import logging
import math
import re
import subprocess
from pathlib import Path
from typing import Any

from .models import VideoMetadata
from .resources import media_tool, media_tool_env

LOGGER = logging.getLogger(__name__)
_METADATA_SCAN_BYTES = 5 * 1024 * 1024
_PROBE_TAGS = (
    "timecode,creation_time,model,com.apple.quicktime.model,product_name,manufacturer"
)


def _fps_from_value(value: str) -> float:
    """Return a usable frame rate from ffprobe's fractional value."""
    try:
        if "/" in value:
            numerator, denominator = value.split("/", maxsplit=1)
            rate = float(numerator) / float(denominator)
        else:
            rate = float(value)
        return rate if math.isfinite(rate) and rate > 0 else 25.0
    except TypeError, ValueError, ZeroDivisionError:
        return 25.0


def _valid_timecode(value: str | None) -> bool:
    return bool(value and re.fullmatch(r"\d{2}:[0-5]\d:[0-5]\d[:;]\d{2,3}", value))


def _find_timecode(
    streams: list[dict[str, Any]], format_tags: dict[str, str], suffix: str
) -> str | None:
    """Find format, MP4 side-data, or stream-tag timecode in that order."""
    if _valid_timecode(format_tags.get("timecode")):
        return format_tags["timecode"]

    if suffix == ".mp4":
        video_stream = next(
            (stream for stream in streams if stream.get("codec_type") == "video"),
            None,
        )
        if video_stream:
            for side_data in video_stream.get("side_data_list", []):
                if side_data.get("side_data_type") == "Timecode" and _valid_timecode(
                    side_data.get("timecode")
                ):
                    return side_data["timecode"]

    for stream in streams:
        timecode = stream.get("tags", {}).get("timecode")
        if _valid_timecode(timecode):
            return timecode
    return None


def _find_camera_model(
    format_tags: dict[str, str], video_streams: list[dict[str, Any]]
) -> str | None:
    keys = (
        "model",
        "com.apple.quicktime.model",
        "product_name",
        "manufacturer",
    )
    tag_sets = [format_tags, *(stream.get("tags", {}) for stream in video_streams)]
    for tags in tag_sets:
        for key in keys:
            if tags.get(key):
                return tags[key]
    return None


def _detect_sony_profile(file_path: Path) -> tuple[str | None, str | None]:
    """Search file boundaries for Sony's embedded XML colour-profile markers."""
    gamma: str | None = None
    primaries: str | None = None

    try:
        with file_path.open("rb") as source:
            size = source.seek(0, 2)
            offsets = [0]
            if size > _METADATA_SCAN_BYTES:
                offsets.append(max(_METADATA_SCAN_BYTES, size - _METADATA_SCAN_BYTES))
            prefix = b""
            for offset in offsets:
                source.seek(offset)
                text = prefix + source.read(_METADATA_SCAN_BYTES).lower()
                if b"s-log3" in text:
                    gamma = "s-log3"
                if b"s-gamut3.cine" in text:
                    primaries = "s-gamut3.cine"
                elif primaries is None and b"s-gamut3" in text:
                    primaries = "s-gamut3"
                if gamma and primaries == "s-gamut3.cine":
                    break
                # A marker can straddle the two adjacent windows on short clips.
                if offset == 0 and size <= 2 * _METADATA_SCAN_BYTES:
                    prefix = text[-(len(b"s-gamut3.cine") - 1) :]
    except OSError:
        LOGGER.exception("Unable to read colour metadata from %s", file_path)
    return gamma, primaries


def local_input_options(file_path: Path) -> list[str]:
    """Open camera clips with the expected demuxer and local file protocol."""
    demuxer = "mxf" if file_path.suffix.lower() == ".mxf" else "mov"
    return ["-protocol_whitelist", "file", "-f", demuxer]


def get_file_info(file_path: Path, *, detect_profile: bool = True) -> VideoMetadata:
    """Probe source metadata and return safe defaults when probing is incomplete."""
    frames = 0
    timecode: str | None = None
    fps = 25.0
    audio_streams = 0
    creation_time: str | None = None
    camera_model: str | None = None

    command = [
        media_tool("ffprobe"),
        "-v",
        "error",
        "-show_entries",
        "stream=codec_type,avg_frame_rate,r_frame_rate,nb_frames,duration:"
        f"stream_disposition=attached_pic:stream_tags={_PROBE_TAGS}:"
        f"format=duration:format_tags={_PROBE_TAGS}:stream_side_data=side_data_type,timecode",
        "-of",
        "json",
        *local_input_options(file_path),
        str(file_path.absolute()),
    ]
    try:
        result = subprocess.run(
            command,
            env=media_tool_env(),
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="ignore",
            check=True,
        )
        data = json.loads(result.stdout)
        streams = data.get("streams", [])
        container = data.get("format", {})
        format_tags = container.get("tags", {})
        video_streams = [
            stream
            for stream in streams
            if stream.get("codec_type") == "video"
            and not stream.get("disposition", {}).get("attached_pic")
        ]
        audio_streams = sum(
            1 for stream in streams if stream.get("codec_type") == "audio"
        )

        if not video_streams:
            message = f"No video stream in {file_path.name}"
            raise ValueError(message)

        video_stream = video_streams[0]
        avg_rate = video_stream.get("avg_frame_rate")
        if avg_rate in (None, "", "0/0", "0/1"):
            avg_rate = video_stream.get("r_frame_rate", "25/1")
        fps = _fps_from_value(avg_rate)
        source_frames = video_stream.get("nb_frames", "")
        if source_frames.isdecimal():
            frames = int(source_frames)
        if not frames:
            for duration in (
                video_stream.get("duration"),
                container.get("duration"),
            ):
                try:
                    seconds = float(duration)
                except TypeError, ValueError:
                    continue
                if math.isfinite(seconds) and seconds > 0:
                    frames = round(seconds * fps)
                    break

        timecode = _find_timecode(streams, format_tags, file_path.suffix.lower())
        creation_time = format_tags.get("creation_time")
        if not creation_time and video_streams:
            video_tags = video_streams[0].get("tags", {})
            creation_time = video_tags.get("creation_time")
        camera_model = _find_camera_model(format_tags, video_streams)
    except subprocess.CalledProcessError as error:
        message = f"FFprobe could not read {file_path.name}: {error.stderr.strip()}"
        raise ValueError(message) from error

    gamma, primaries = (
        _detect_sony_profile(file_path) if detect_profile else (None, None)
    )
    return VideoMetadata(
        frames=frames,
        timecode=timecode,
        fps=fps,
        audio_streams=audio_streams,
        creation_time=creation_time,
        camera_model=camera_model,
        gamma=gamma,
        color_primaries=primaries,
    )
