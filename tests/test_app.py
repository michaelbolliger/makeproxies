import tomllib
from pathlib import Path

import pytest
from rich.progress import Progress

from makeproxies import __version__, app
from makeproxies.models import VideoMetadata


def test_cli_version_is_exposed(capsys: pytest.CaptureFixture[str]) -> None:
    with pytest.raises(SystemExit) as error:
        app.main(["--version"])

    assert error.value.code == 0
    assert __version__ in capsys.readouterr().out


def test_jobs_must_be_positive() -> None:
    with pytest.raises(SystemExit) as error:
        app.build_parser().parse_args(["--jobs", "0"])

    assert error.value.code == 2


def test_discover_input_files_sorts_and_filters(tmp_path: Path) -> None:
    (tmp_path / "B.MP4").touch()
    (tmp_path / "a.mxf").touch()
    (tmp_path / "notes.txt").touch()

    assert app.discover_input_files(tmp_path, recursive=False) == [
        tmp_path / "a.mxf",
        tmp_path / "B.MP4",
    ]


def test_dry_run_prints_command_and_does_not_create_output(
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
    tmp_path: Path,
) -> None:
    source = tmp_path / "clip.mp4"
    source.touch()
    output_dir = tmp_path / "proxies"
    monkeypatch.setattr(
        app,
        "get_file_info",
        lambda _path: VideoMetadata(frames=10, audio_streams=1),
    )
    progress = Progress()
    task_id = progress.add_task("test", total=None)

    result = app.process_file(
        source,
        output_dir,
        tmp_path / "look.cube",
        False,
        "libx264",
        "skip",
        True,
        task_id,
        progress,
        False,
        False,
        False,
        "_Proxy",
    )

    assert result.success
    assert "DRY RUN: ffmpeg" in capsys.readouterr().out
    assert not output_dir.exists()


def test_default_version_matches_project_metadata() -> None:
    pyproject = Path(__file__).resolve().parents[1] / "pyproject.toml"
    with pyproject.open("rb") as config_file:
        project = tomllib.load(config_file)["project"]

    assert project["version"] == __version__


def test_recursive_discovery_excludes_nested_output(tmp_path: Path) -> None:
    output = tmp_path / "proxies"
    output.mkdir()
    (output / "previous.mp4").touch()
    source = tmp_path / "clip.mxf"
    source.touch()
    assert app.discover_input_files(tmp_path, True, output) == [source]


@pytest.mark.parametrize("mode", ["skip", "rename", "overwrite"])
def test_batch_reserves_sources_and_destinations(tmp_path: Path, mode: str) -> None:
    source = tmp_path / "clip.mp4"
    batch = app.BatchOutputs([source])
    other_source = tmp_path / "card" / "clip.mxf"
    options = {"sort_by_date": False, "suffix": "", "overwrite_mode": mode}
    if mode == "overwrite":
        with pytest.raises(ValueError, match="Output would replace"):
            batch.plan(other_source, tmp_path, VideoMetadata(), **options)
    else:
        first = batch.plan(other_source, tmp_path, VideoMetadata(), **options)
        second = batch.plan(other_source, tmp_path, VideoMetadata(), **options)
        assert first.skipped == (mode == "skip")
        assert second.skipped == (mode == "skip")
        if mode == "rename":
            assert first.path.name == "clip-1.mp4"
            assert second.path.name == "clip-2.mp4"


@pytest.mark.parametrize("retry_succeeds", [True, False])
def test_hardware_retry_preserves_existing_proxy_on_failure(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch, retry_succeeds: bool
) -> None:
    source = tmp_path / "clip.mxf"
    original_proxy = tmp_path / "clip.mp4"
    original_proxy.write_bytes(b"original proxy")
    encoders = []

    def fake_ffmpeg(command, _progress, _task):
        encoder = command[command.index("-c:v") + 1]
        encoders.append(encoder)
        Path(command[-1]).write_bytes(b"replacement")
        if encoder == "libx264" and retry_succeeds:
            return 0, ""
        return 1, "test encoder failure"

    monkeypatch.setattr(app, "get_file_info", lambda _path: VideoMetadata(frames=10))
    monkeypatch.setattr(app, "_run_ffmpeg", fake_ffmpeg)
    progress = Progress()
    task_id = progress.add_task("test", total=None)
    result = app.process_file(
        source,
        tmp_path,
        tmp_path / "unused.cube",
        False,
        "h264_nvenc",
        "overwrite",
        False,
        task_id,
        progress,
        False,
        False,
        False,
        "",
    )
    assert encoders == ["h264_nvenc", "libx264"]
    assert result.success == retry_succeeds
    assert original_proxy.read_bytes() == (
        b"replacement" if retry_succeeds else b"original proxy"
    )
    assert list(tmp_path.iterdir()) == [original_proxy]
