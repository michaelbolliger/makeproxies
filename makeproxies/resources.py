"""Paths used by source and PyInstaller builds."""

import sys
from pathlib import Path


def application_dir() -> Path:
    """Return the directory beside which user-managed files are stored."""
    if getattr(sys, "frozen", False):
        return Path(sys.executable).resolve().parent
    return Path(__file__).resolve().parent.parent


def bundled_resource(relative_path: str) -> Path:
    """Return a resource path, including when running from a one-file binary."""
    bundle_dir = Path(getattr(sys, "_MEIPASS", application_dir()))
    return bundle_dir / relative_path


SCRIPT_DIR = application_dir()
DEFAULT_INPUT_DIR = SCRIPT_DIR / "input"
DEFAULT_OUTPUT_DIR = SCRIPT_DIR / "output"
SONY_LUT_NAMES = {
    "s-gamut3.cine": "SL3SG3Ctos709.cube",
    "s-gamut3": "SL3SG3tos709.cube",
}


def sony_lut(profile: str | None) -> Path | None:
    """Find the corresponding s709 LUT if available with the application."""
    name = SONY_LUT_NAMES.get(profile or "")
    if name is None:
        return None
    bundled = bundled_resource(f"lut/{name}")
    return bundled if bundled.is_file() else SCRIPT_DIR / "lut" / name
