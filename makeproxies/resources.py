"""Paths used by source and PyInstaller builds."""

import os
import shutil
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


def media_tool(name: str) -> str:
    """Prefer PATH, then look beside a packaged Makeproxies executable."""
    if os.name == "nt":
        filename = f"{name}.exe"
        directories = [Path(entry.strip('"')) for entry in os.get_exec_path() if entry]
        if getattr(sys, "frozen", False):
            directories.append(SCRIPT_DIR)
        for directory in directories:
            candidate = directory / filename
            if candidate.is_file():
                return str(candidate.absolute())
        message = f"Missing {filename}. Install FFmpeg with FFprobe on PATH or beside the packaged executable."
        raise FileNotFoundError(message)
    if not getattr(sys, "frozen", False):
        return name
    found = shutil.which(name)
    if found:
        return str(Path(found).absolute())
    return str(SCRIPT_DIR / name)


def media_tool_env() -> dict[str, str] | None:
    """Let external Linux tools load their own libraries outside the bundle."""
    if not (getattr(sys, "frozen", False) and sys.platform.startswith("linux")):
        return None
    env = os.environ.copy()
    original = env.pop("LD_LIBRARY_PATH_ORIG", None)
    if original is None:
        env.pop("LD_LIBRARY_PATH", None)
    else:
        env["LD_LIBRARY_PATH"] = original
    return env
