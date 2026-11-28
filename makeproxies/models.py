"""Data objects shared by probing, planning, and transcoding code."""

from dataclasses import dataclass
from pathlib import Path


@dataclass(frozen=True)
class VideoMetadata:
    """The source properties needed to create a proxy."""

    frames: int = 0
    timecode: str | None = None
    fps: float = 25.0
    audio_streams: int = 0
    creation_time: str | None = None
    camera_model: str | None = None
    gamma: str | None = None
    color_primaries: str | None = None


@dataclass(frozen=True)
class OutputPlan:
    """The selected output path and whether it should be skipped."""

    path: Path
    skipped: bool = False


@dataclass(frozen=True)
class JobResult:
    """The terminal state of one conversion job."""

    source: Path
    success: bool
    skipped: bool = False
