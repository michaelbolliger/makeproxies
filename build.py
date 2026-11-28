"""Build a one-file Makeproxies executable with its default LUT included."""

import os
from pathlib import Path

from PyInstaller.__main__ import run

from makeproxies.resources import SONY_LUT_NAMES

PROJECT_ROOT = Path(__file__).resolve().parent


def main() -> None:
    """Run PyInstaller with platform-correct bundled-data syntax."""
    assets = []
    for name in SONY_LUT_NAMES.values():
        lut_file = PROJECT_ROOT / "lut" / name
        if lut_file.is_file():
            assets.extend(["--add-data", f"{lut_file}{os.pathsep}lut"])
    run(
        [
            "--noconfirm",
            "--onefile",
            "--name",
            "makeproxies",
            *assets,
            str(PROJECT_ROOT / "main.py"),
        ]
    )


if __name__ == "__main__":
    main()
