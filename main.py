"""PyInstaller-compatible entry point for Makeproxies."""

import sys

from makeproxies.app import main

if __name__ == "__main__":
    sys.exit(main())
