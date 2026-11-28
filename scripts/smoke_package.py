"""Verify that a built executable starts and can resolve bundled resources."""

import subprocess
import sys
import tempfile
from pathlib import Path

from PyInstaller.archive.readers import CArchiveReader

LUT_MISMATCH = "Packaged LUT files do not match the source assets"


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
        temporary_path = Path(temporary_directory)
        subprocess.run(
            [
                str(binary),
                "--input",
                str(project_root / "README.md"),
                "--output",
                str(temporary_path / "output"),
                "--log-dir",
                str(temporary_path / "logs"),
            ],
            check=True,
        )


if __name__ == "__main__":
    main()
