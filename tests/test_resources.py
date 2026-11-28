from pathlib import Path

from makeproxies import resources


def test_frozen_tools_prefer_path_then_executable_folder(tmp_path: Path, monkeypatch):
    tools = tmp_path / "system"
    tools.mkdir()
    name = "ffmpeg.exe" if resources.os.name == "nt" else "ffmpeg"
    on_path = tools / name
    on_path.touch(mode=0o755)
    sidecar = tmp_path / name
    sidecar.touch(mode=0o755)
    monkeypatch.setattr(resources.sys, "frozen", True, raising=False)
    monkeypatch.setattr(resources, "SCRIPT_DIR", tmp_path)
    monkeypatch.setenv("PATH", str(tools))
    assert resources.media_tool("ffmpeg") == str(on_path)
    on_path.unlink()
    assert resources.media_tool("ffmpeg") == str(sidecar)


def test_frozen_linux_restores_system_library_path(monkeypatch):
    monkeypatch.setattr(resources.sys, "frozen", True, raising=False)
    monkeypatch.setattr(resources.sys, "platform", "linux")
    monkeypatch.setenv("LD_LIBRARY_PATH", "/bundle")
    monkeypatch.delenv("LD_LIBRARY_PATH_ORIG", raising=False)
    assert "LD_LIBRARY_PATH" not in resources.media_tool_env()
    monkeypatch.setenv("LD_LIBRARY_PATH_ORIG", "/opt/ffmpeg/lib")
    assert resources.media_tool_env()["LD_LIBRARY_PATH"] == "/opt/ffmpeg/lib"
    assert resources.os.environ["LD_LIBRARY_PATH"] == "/bundle"
