import json
from pathlib import Path
from types import SimpleNamespace

from makeproxies import media


def test_get_file_info_reads_probe_metadata_and_sony_markers(
    monkeypatch, tmp_path: Path
) -> None:
    source = tmp_path / "sony.mp4"
    source.write_bytes(b"header S-Log3 metadata S-Gamut3 trailer")
    probe_payload = {
        "streams": [
            {
                "codec_type": "video",
                "avg_frame_rate": "30000/1001",
                "nb_frames": "120",
                "tags": {"com.apple.quicktime.model": "Sony FX3"},
                "side_data_list": [
                    {"side_data_type": "Timecode", "timecode": "01:02:03:04"}
                ],
            },
            {"codec_type": "audio"},
            {"codec_type": "audio"},
        ],
        "format": {"tags": {"creation_time": "2026-07-17T12:00:00Z"}},
    }

    def fake_run(command, **_kwargs):
        assert "-count_packets" not in command
        return SimpleNamespace(stdout=json.dumps(probe_payload))

    monkeypatch.setattr(media.subprocess, "run", fake_run)

    info = media.get_file_info(source)

    assert info.frames == 120
    assert info.fps == 30000 / 1001
    assert info.audio_streams == 2
    assert info.timecode == "01:02:03:04"
    assert info.creation_time == "2026-07-17T12:00:00Z"
    assert info.camera_model == "Sony FX3"
    assert info.gamma == "s-log3"
    assert info.color_primaries == "s-gamut3"


def test_duration_estimates_frames_without_scanning_packets(
    monkeypatch, tmp_path: Path
) -> None:
    source = tmp_path / "clip.mxf"
    source.write_bytes(b"metadata")

    def fake_run(command, **_kwargs):
        assert "-count_packets" not in command
        return SimpleNamespace(
            stdout=json.dumps(
                {
                    "streams": [
                        {
                            "codec_type": "video",
                            "avg_frame_rate": "0/0",
                            "r_frame_rate": "25/1",
                        }
                    ],
                    "format": {
                        "duration": "1.68",
                        "tags": {"modification_date": "2000-01-01"},
                    },
                }
            )
        )

    monkeypatch.setattr(media.subprocess, "run", fake_run)
    info = media.get_file_info(source)
    assert info.frames == 42
    assert info.creation_time is None


def test_invalid_frame_rate_uses_safe_default() -> None:
    assert media._fps_from_value("invalid") == 25.0
    assert media._fps_from_value("25/0") == 25.0
