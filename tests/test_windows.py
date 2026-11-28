import ctypes
import runpy
import sys
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import Mock

import pytest

from makeproxies import app, transcode


def test_windows_preview_quotes_powershell_literals(monkeypatch) -> None:
    monkeypatch.setattr(transcode, "os", SimpleNamespace(name="nt"))
    executable = r"C:\Video Tools\ffmpeg.exe"
    command = [
        executable,
        "-vf",
        "drawtext=text='A';scale=1280:720",
        "‘A’ $x & B‚‛.mp4",
    ]
    assert transcode.format_command(command) == (
        f"& '{executable}' '-vf' 'drawtext=text=''A'';scale=1280:720' "
        "'‘‘A’’ $x & B‚‚‛‛.mp4'"
    )


@pytest.mark.parametrize(
    ("platform", "frozen", "reset_expected"),
    [("win32", True, True), ("win32", False, False), ("linux", True, False)],
)
def test_entrypoint_restores_dll_search_path(
    monkeypatch, platform, frozen, reset_expected
):
    kernel = Mock()
    monkeypatch.setattr(
        ctypes, "windll", SimpleNamespace(kernel32=kernel), raising=False
    )
    monkeypatch.setattr(sys, "platform", platform)
    monkeypatch.setattr(sys, "frozen", frozen, raising=False)
    monkeypatch.setattr(app, "main", lambda: 0)
    with pytest.raises(SystemExit) as exit_info:
        runpy.run_path(
            str(Path(__file__).resolve().parents[1] / "main.py"), run_name="__main__"
        )
    assert exit_info.value.code == 0
    if reset_expected:
        kernel.SetDllDirectoryW.assert_called_once_with(None)
    else:
        kernel.SetDllDirectoryW.assert_not_called()
