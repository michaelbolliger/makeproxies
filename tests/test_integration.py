import json
import shutil
import subprocess
import sys
from pathlib import Path

import pytest

from makeproxies import app


@pytest.mark.integration
@pytest.mark.parametrize(
    ("extension", "codec", "video_encoder", "audio_encoder"),
    [
        ("mp4", "avc", "libx264", "aac"),
        ("mxf", "hevc", "mpeg2video", "pcm_s16le"),
    ],
)
def test_cpu_conversion_creates_720p_proxy(
    tmp_path: Path, extension: str, codec: str, video_encoder: str, audio_encoder: str
) -> None:
    if not shutil.which("ffmpeg") or not shutil.which("ffprobe"):
        pytest.skip("FFmpeg and FFprobe are required for the integration test")

    project_root = Path(__file__).resolve().parents[1]
    stem = "-source's [A], 100%"
    source = tmp_path / f"{stem}.{extension}"
    output_dir = tmp_path / "-output"
    subprocess.run(
        [
            "ffmpeg",
            "-y",
            "-f",
            "lavfi",
            "-i",
            "testsrc2=size=320x240:rate=25",
            "-f",
            "lavfi",
            "-i",
            "sine=frequency=1000:sample_rate=48000",
            "-t",
            "1",
            "-shortest",
            "-map",
            "0:v",
            "-map",
            "1:a",
            "-map",
            "1:a",
            "-c:v",
            video_encoder,
            "-c:a",
            audio_encoder,
            "-timecode",
            "01:02:03:04",
            "-metadata",
            "creation_time=2026-07-17T12:00:00Z",
            str(source),
        ],
        check=True,
        capture_output=True,
        text=True,
    )

    lut_args = ["--no-lut"]
    if extension == "mp4":
        # Put the markers within the same search window as embedded camera metadata.
        payload = b"S-Log3 S-Gamut3.Cine"
        with source.open("ab") as handle:
            handle.write((len(payload) + 8).to_bytes(4, "big") + b"free" + payload)
        lut_path = tmp_path / "look's [A], 100%.cube"
        lut_path.write_text(
            "LUT_3D_SIZE 2\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n",
            encoding="ascii",
        )
        lut_args = ["--lut-file", str(lut_path)]

    conversion = subprocess.run(
        [
            sys.executable,
            str(project_root / "main.py"),
            f"--input={source.name}",
            f"--output={output_dir.name}",
            "--log-dir",
            str(tmp_path / "logs"),
            *lut_args,
            "--cpu",
            "--verbose",
            "--codec",
            codec,
        ],
        cwd=tmp_path,
        check=False,
        capture_output=True,
        text=True,
    )

    assert conversion.returncode == 0, conversion.stderr + conversion.stdout
    proxy = output_dir / f"{stem}.mp4"
    assert proxy.exists()
    probe = subprocess.run(
        [
            "ffprobe",
            "-v",
            "error",
            "-show_entries",
            "stream=codec_type,codec_name,width,height,sample_aspect_ratio,channels:format_tags",
            "-of",
            "json",
            str(proxy),
        ],
        check=True,
        capture_output=True,
        text=True,
    )
    data = json.loads(probe.stdout)
    streams = data["streams"]
    video = next(stream for stream in streams if stream["codec_type"] == "video")
    audio = next(stream for stream in streams if stream["codec_type"] == "audio")
    assert video["codec_name"] == ("h264" if codec == "avc" else "hevc")
    assert (video["width"], video["height"]) == (1280, 720)
    assert video["sample_aspect_ratio"] == "1:1"
    assert audio["channels"] == 2
    assert data["format"]["tags"]["timecode"] == "01:02:03:04"
    if extension == "mp4":
        assert data["format"]["tags"]["creation_time"].startswith("2026-07-17T12:00:00")
        assert "lut3d=" in (tmp_path / "logs" / "makeproxies.log").read_text()


@pytest.mark.integration
def test_dry_run_rejects_unreadable_clip(tmp_path: Path) -> None:
    if not shutil.which("ffmpeg") or not shutil.which("ffprobe"):
        pytest.skip("FFmpeg and FFprobe are required")
    source = tmp_path / "broken.mp4"
    source.write_bytes(b"invalid camera clip")

    output = tmp_path / "proxies"
    assert (
        app.main(
            [
                "--input",
                str(source),
                "--output",
                str(output),
                "--log-dir",
                str(tmp_path / "logs"),
                "--dry-run",
            ]
        )
        == 1
    )
    assert not output.exists()
