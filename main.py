"""PyInstaller-compatible entry point for Makeproxies."""

import sys

from makeproxies.app import main

if __name__ == "__main__":
    if sys.platform == "win32" and getattr(sys, "frozen", False):
        import ctypes

        # External FFmpeg processes inherit the PyInstaller DLL search path.
        # Restore Windows defaults once, before conversion workers start.
        if not ctypes.windll.kernel32.SetDllDirectoryW(None):
            raise ctypes.WinError()
    sys.exit(main())
