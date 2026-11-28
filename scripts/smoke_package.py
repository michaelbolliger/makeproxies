"""Verify that a built executable starts and can resolve bundled resources."""

import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

from PyInstaller.archive.readers import CArchiveReader

LUT_MISMATCH = "Packaged LUT files do not match the source assets"
FIRST_RUN_FAILURE = "The packaged application did not create its default input folder"
WRONG_SIZE = "The packaged application did not produce a 1280x720 video stream"


def main() -> None:
    project_root = Path(__file__).resolve().parent.parent
    binary_name = "makeproxies.exe" if sys.platform == "win32" else "makeproxies"
    binary = project_root / "dist" / binary_name
    if not binary.exists():
        raise FileNotFoundError(binary)

    archive = CArchiveReader(str(binary))
    entries = {entry.replace("\\", "/") for entry in archive.toc}
    expected = {"lut/SL3SG3Ctos709.cube", "lut/SL3SG3tos709.cube"}
    present = {name for name in expected if (project_root / name).is_file()}
    if entries & expected != present:
        raise RuntimeError(LUT_MISMATCH, present, entries & expected)

    subprocess.run([str(binary), "--version"], check=True)
    subprocess.run([str(binary), "--help"], check=True)
    with tempfile.TemporaryDirectory() as temporary_directory:
        install_dir = Path(temporary_directory) / "Makeproxies Smoke"
        install_dir.mkdir()
        installed = shutil.copy2(binary, install_dir)
        subprocess.run([installed], cwd=temporary_directory, check=True)
        inputs = install_dir / "input"
        if not inputs.is_dir():
            raise RuntimeError(FIRST_RUN_FAILURE)
        ffmpeg = shutil.which("ffmpeg")
        ffprobe = shutil.which("ffprobe")
        if not (ffmpeg and ffprobe):
            print(
                "First-run check passed. Install FFmpeg for the conversion smoke test."
            )
            return
        subprocess.run(
            [
                ffmpeg,
                "-v",
                "error",
                "-f",
                "lavfi",
                "-i",
                "color=size=64x48:rate=25",
                "-frames:v",
                "2",
                "-c:v",
                "mpeg4",
                str(inputs / "camera clip.mp4"),
            ],
            check=True,
        )
        env = os.environ.copy()
        if os.name == "posix":
            # Exercise the portable install with no media tools on PATH.
            (install_dir / "ffmpeg").symlink_to(ffmpeg)
            (install_dir / "ffprobe").symlink_to(ffprobe)
            env["PATH"] = str(temporary_directory)
        subprocess.run(
            [installed, "--cpu"], cwd=temporary_directory, env=env, check=True
        )
        size = subprocess.check_output(
            [
                ffprobe,
                "-v",
                "error",
                "-select_streams",
                "V:0",
                "-show_entries",
                "stream=width,height",
                "-of",
                "csv=p=0:s=x",
                str(install_dir / "output" / "camera clip.mp4"),
            ],
            text=True,
        ).strip()
        if size != "1280x720":
            raise RuntimeError(WRONG_SIZE, size)


if __name__ == "__main__":
    main()
