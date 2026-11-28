"""FFmpeg encoder selection, output planning, and command construction."""

import logging
import os
import platform
import re
import shlex
import subprocess
from collections.abc import Set
from datetime import date
from pathlib import Path

from .media import local_input_options
from .models import OutputPlan, VideoMetadata
from .resources import media_tool, media_tool_env

LOGGER = logging.getLogger(__name__)
FFMPEG_NOT_FOUND_MESSAGE = "ffmpeg not found in PATH."
OUTPUT_COLLISION_MESSAGE = "Output would replace a source or another job in this batch"


def output_key(path: Path) -> str:
    """Identify path aliases and conservatively treat case variants as collisions."""
    return str(path.resolve()).casefold()


def select_encoder(
    codec: str,
    *,
    force_cpu: bool,
    system_name: str,
    available_encoders: str,
) -> str:
    """Choose a supported encoder from FFmpeg's reported capabilities."""
    codec_prefix = "hevc" if codec == "hevc" else "h264"
    fallback = "libx265" if codec == "hevc" else "libx264"
    if force_cpu:
        return fallback

    encoder_families = {
        "Darwin": ("videotoolbox",),
        "Windows": ("nvenc", "qsv", "amf"),
        # VAAPI requires device initialisation and upload filters. Do not select it
        # until that workflow is implemented and verified on real hardware.
        "Linux": ("nvenc", "qsv"),
    }
    for family in encoder_families.get(system_name, ()):
        candidate = f"{codec_prefix}_{family}"
        if candidate in available_encoders.split():
            return candidate
    return fallback


def get_encoder(codec: str, force_cpu: bool = False) -> str:
    """Read FFmpeg's encoder list and select the best supported encoder."""
    if force_cpu:
        return select_encoder(
            codec,
            force_cpu=True,
            system_name=platform.system(),
            available_encoders="",
        )
    try:
        result = subprocess.run(
            [media_tool("ffmpeg"), "-hide_banner", "-encoders"],
            env=media_tool_env(),
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="ignore",
            check=False,
        )
    except FileNotFoundError as error:
        raise RuntimeError(FFMPEG_NOT_FOUND_MESSAGE) from error

    encoder = select_encoder(
        codec,
        force_cpu=False,
        system_name=platform.system(),
        available_encoders=result.stdout,
    )
    LOGGER.info("Selected video encoder: %s", encoder)
    return encoder


def plan_output(
    file_path: Path,
    output_dir: Path,
    metadata: VideoMetadata,
    *,
    sort_by_date: bool,
    suffix: str,
    overwrite_mode: str,
    reserved: Set[str] = frozenset(),
) -> OutputPlan:
    """Select an output file without creating, removing, or overwriting anything."""
    final_output_dir = output_dir
    creation_time = metadata.creation_time
    if sort_by_date and creation_time:
        try:
            final_output_dir = (
                output_dir / date.fromisoformat(creation_time[:10]).isoformat()
            )
        except ValueError:
            LOGGER.warning(
                "Could not parse creation date %r for %s", creation_time, file_path
            )

    base_name = file_path.stem
    output_file = final_output_dir / f"{base_name}{suffix}.mp4"
    source_key = output_key(file_path)

    def protected(path: Path) -> bool:
        key = output_key(path)
        return key == source_key or key in reserved

    def occupied(path: Path) -> bool:
        return path.exists(follow_symlinks=False) or protected(path)

    if not occupied(output_file):
        return OutputPlan(output_file)

    if overwrite_mode != "rename" and output_file.is_dir():
        raise IsADirectoryError(output_file)
    if overwrite_mode == "skip":
        return OutputPlan(output_file, skipped=True)
    if overwrite_mode == "rename":
        number = 1
        while True:
            output_file = final_output_dir / f"{base_name}{suffix}-{number}.mp4"
            if not occupied(output_file):
                break
            number += 1
    elif protected(output_file):
        raise ValueError(OUTPUT_COLLISION_MESSAGE, str(output_file))
    return OutputPlan(output_file)


def _escape_filter_value(value: str) -> str:
    # FFmpeg parses each option value, then the filtergraph surrounding it.
    option = re.sub(r"([\\':\s])", r"\\\1", value)
    return re.sub(r"([\\'\[\],;\s])", r"\\\1", option)


def build_video_filters(
    metadata: VideoMetadata,
    *,
    lut_path: Path | None,
    use_lut: bool,
    overlays_supported: bool,
    file_name: str,
) -> list[str]:
    """Build the ordered video-filter list used for every proxy."""
    filters = [
        "scale=w='max(2,trunc(min(1280,720*dar)/2)*2)':"
        "h='max(2,trunc(min(720,1280/dar)/2)*2)'",
        "setsar=1",
        "pad=1280:720:(ow-iw)/2:(oh-ih)/2",
    ]
    gamma = (metadata.gamma or "").lower()
    primaries = (metadata.color_primaries or "").lower()
    if (
        use_lut
        and lut_path is not None
        and "s-log3" in gamma
        and "s-gamut3" in primaries
    ):
        filters.append(
            f"lut3d=file={_escape_filter_value(lut_path.as_posix())}:interp=tetrahedral"
        )

    if not overlays_supported:
        return filters

    timecode = metadata.timecode
    escaped_timecode = _escape_filter_value(timecode or "UNKNOWN")
    if timecode:
        filters.append(
            f"drawtext=timecode={escaped_timecode}:r={metadata.fps}:fontsize=20:"
            "fontcolor=white:box=1:boxcolor=black@0.8:boxborderw=6:"
            "shadowcolor=black:shadowx=2:shadowy=2:x=20:y=(h-35)"
        )
    else:
        filters.append(
            f"drawtext=text={escaped_timecode}:x=20:y=(h-35):fontsize=20:"
            "fontcolor=white:box=1:boxcolor=black@0.8:boxborderw=6:"
            "shadowcolor=black:shadowx=2:shadowy=2"
        )

    filters.append(
        f"drawtext=text={_escape_filter_value(file_name)}:expansion=none:x=(w-text_w-20):y=(h-35):"
        "fontsize=20:fontcolor=white:box=1:boxcolor=black@0.8:boxborderw=6:"
        "shadowcolor=black:shadowx=2:shadowy=2"
    )
    return filters


def build_ffmpeg_command(
    file_path: Path,
    output_file: Path,
    metadata: VideoMetadata,
    *,
    lut_path: Path | None,
    use_lut: bool,
    encoder: str,
    overlays_supported: bool,
    overwrite: bool = True,
) -> list[str]:
    """Return the complete FFmpeg invocation for a single proxy job."""
    video_filters = build_video_filters(
        metadata,
        lut_path=lut_path,
        use_lut=use_lut,
        overlays_supported=overlays_supported,
        file_name=file_path.stem,
    )
    filter_complex = [f"[0:V:0]{','.join(video_filters)}[v_out]"]
    audio_mapped = metadata.audio_streams > 0
    if audio_mapped:
        inputs = "".join(f"[0:a:{index}]" for index in range(metadata.audio_streams))
        filter_complex.append(
            f"{inputs}amix=inputs={metadata.audio_streams}:"
            "dropout_transition=0,aformat=channel_layouts=mono[a_out]"
        )

    command = [
        media_tool("ffmpeg"),
        "-y" if overwrite else "-n",
        "-hide_banner",
        "-loglevel",
        "error",
        "-nostdin",
        *local_input_options(file_path),
        "-i",
        str(file_path.absolute()),
        "-filter_complex",
        ";".join(filter_complex),
        "-map",
        "[v_out]",
    ]
    if audio_mapped:
        command.extend(["-map", "[a_out]"])

    command.extend(["-c:v", encoder])
    if "videotoolbox" in encoder:
        command.extend(["-q:v", "50"])
    elif "nvenc" in encoder:
        command.extend(["-preset", "p4", "-cq", "28"])
    elif "qsv" in encoder:
        command.extend(["-global_quality", "28"])
    elif "amf" in encoder:
        command.extend(["-b:v", "3M"])
    else:
        command.extend(["-preset", "fast", "-crf", "23"])

    command.extend(["-pix_fmt", "yuv420p"])
    if "hevc" in encoder or "x265" in encoder:
        command.extend(["-tag:v", "hvc1"])

    command.extend(
        [
            "-c:a",
            "aac",
            "-b:a",
            "192k",
            "-ac",
            "2",
            "-progress",
            "pipe:1",
            "-nostats",
            "-map_metadata",
            "-1",
        ]
    )
    if metadata.timecode:
        command.extend(
            [
                "-timecode",
                metadata.timecode,
                "-metadata",
                f"timecode={metadata.timecode}",
            ]
        )
    else:
        command.extend(["-metadata", "timecode="])
    if metadata.creation_time:
        command.extend(
            [
                "-metadata",
                f"creation_time={metadata.creation_time}",
                "-metadata",
                f"original_creation_time={metadata.creation_time}",
            ]
        )
    command.extend(
        ["-movflags", "+faststart+use_metadata_tags", str(output_file.absolute())]
    )
    return command


def format_command(command: list[str]) -> str:
    """Format a command for PowerShell on Windows or a POSIX shell elsewhere."""
    if os.name == "nt":
        # PowerShell also recognizes the four typographic single quotes.
        quotes = str.maketrans({char: char * 2 for char in "'‘’‚‛"})
        return "& " + " ".join(f"'{arg.translate(quotes)}'" for arg in command)
    return shlex.join(command)
