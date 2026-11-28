from pathlib import Path

import pytest

from makeproxies.models import VideoMetadata
from makeproxies.transcode import (
    build_ffmpeg_command,
    build_video_filters,
    plan_output,
    select_encoder,
)


@pytest.mark.parametrize(
    ("codec", "system_name", "available", "expected"),
    [
        ("avc", "Darwin", "h264_videotoolbox", "h264_videotoolbox"),
        ("hevc", "Windows", "hevc_nvenc hevc_qsv", "hevc_nvenc"),
        ("avc", "Windows", "h264_qsv h264_amf", "h264_qsv"),
        ("hevc", "Linux", "hevc_qsv", "hevc_qsv"),
        ("avc", "Linux", "h264_vaapi", "libx264"),
        ("hevc", "Other", "hevc_nvenc", "libx265"),
    ],
)
def test_encoder_selection(codec, system_name, available, expected) -> None:
    assert (
        select_encoder(
            codec,
            force_cpu=False,
            system_name=system_name,
            available_encoders=available,
        )
        == expected
    )


def test_cpu_encoder_selection_overrides_hardware() -> None:
    assert (
        select_encoder(
            "hevc",
            force_cpu=True,
            system_name="Darwin",
            available_encoders="hevc_videotoolbox",
        )
        == "libx265"
    )


def test_output_planning_sorts_by_date_and_retains_suffix_when_renaming(
    tmp_path: Path,
) -> None:
    metadata = VideoMetadata(creation_time="2026-07-17T12:00:00Z")
    existing_dir = tmp_path / "2026-07-17"
    existing_dir.mkdir(parents=True)
    (existing_dir / "clip_Proxy.mp4").touch()

    skipped = plan_output(
        tmp_path / "clip.mp4",
        tmp_path,
        metadata,
        sort_by_date=True,
        suffix="_Proxy",
        overwrite_mode="skip",
    )
    renamed = plan_output(
        tmp_path / "clip.mp4",
        tmp_path,
        metadata,
        sort_by_date=True,
        suffix="_Proxy",
        overwrite_mode="rename",
    )

    assert skipped.skipped
    assert renamed.path == existing_dir / "clip_Proxy-1.mp4"


def test_slog_filters_include_lut_and_overlays(tmp_path: Path) -> None:
    metadata = VideoMetadata(
        timecode="01:02:03:04",
        fps=25,
        gamma="s-log3",
        color_primaries="s-gamut3",
    )

    filters = build_video_filters(
        metadata,
        lut_path=tmp_path / "look.cube",
        use_lut=True,
        overlays_supported=True,
        file_name="clip",
    )

    assert filters[0].startswith("scale=")
    assert "pad=1280:720:(ow-iw)/2:(oh-ih)/2" in filters
    assert any(filter_.startswith("lut3d=") for filter_ in filters)
    assert any(r"timecode=01\\:02\\:03\\:04" in filter_ for filter_ in filters)
    assert any("text=clip:expansion=none" in filter_ for filter_ in filters)


@pytest.mark.parametrize("encoder", ["libx264", "libx265"])
def test_ffmpeg_command_maps_audio_and_preserves_expected_metadata(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch, encoder: str
) -> None:
    monkeypatch.chdir(tmp_path)
    source = Path("-clip.mp4")
    output = Path("-output") / "clip.mp4"
    metadata = VideoMetadata(
        frames=10,
        timecode="01:02:03:04",
        audio_streams=2,
        creation_time="2026-07-17T12:00:00Z",
    )

    command = build_ffmpeg_command(
        source,
        output,
        metadata,
        lut_path=tmp_path / "look.cube",
        use_lut=False,
        encoder=encoder,
        overlays_supported=False,
    )

    filter_complex = command[command.index("-filter_complex") + 1]
    assert "[0:a:0][0:a:1]amix=inputs=2" in filter_complex
    assert command[command.index("-c:v") : command.index("-c:v") + 2] == [
        "-c:v",
        encoder,
    ]
    assert "original_creation_time=2026-07-17T12:00:00Z" in command
    assert command[command.index("-i") + 1] == str(source.absolute())
    assert command[command.index("-pix_fmt") + 1] == "yuv420p"
    assert ("hvc1" in command) == (encoder == "libx265")
    assert command[-1] == str(output.absolute())


@pytest.mark.parametrize("mode", ["skip", "overwrite", "rename"])
def test_directory_at_output_path(tmp_path: Path, mode: str) -> None:
    (tmp_path / "clip.mp4").mkdir()

    def plan():
        return plan_output(
            tmp_path / "clip.mxf",
            tmp_path,
            VideoMetadata(),
            sort_by_date=False,
            suffix="",
            overwrite_mode=mode,
        )

    if mode == "rename":
        assert plan().path == tmp_path / "clip-1.mp4"
    else:
        with pytest.raises(IsADirectoryError):
            plan()
