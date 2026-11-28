# Makeproxies – Codex Guide

## Project purpose

Makeproxies is a cross-platform Python CLI for converting `.mxf` and `.mp4`
camera footage into 1280×720 MP4 editing proxies. It uses FFmpeg/FFprobe for
media processing, Rich for terminal progress, and PyInstaller for standalone
binaries.

## Code layout

- `main.py` — minimal PyInstaller-compatible entry point.
- `makeproxies/app.py` — CLI parsing, input discovery, progress UI, job
  orchestration, logging, and exit statuses.
- `makeproxies/media.py` — FFprobe metadata extraction and Sony S-Log3/
  S-Gamut3 marker detection.
- `makeproxies/transcode.py` — encoder selection, output-path planning, and
  FFmpeg command construction.
- `makeproxies/resources.py` — source versus bundled-resource paths.
- `tests/` — unit tests and an FFmpeg CPU integration test.
- `build.py` — PyInstaller build helper that bundles locally available Sony LUTs.
- `.github/workflows/main.yml` — quality checks, platform builds, smoke tests,
  and tag-triggered releases.

## Development workflow

Use Python 3.15+ and `uv`. FFmpeg and FFprobe must be available on `PATH` for
real conversions and the integration test.

```bash
uv sync --locked --all-groups
uv run ruff format --check .
uv run ruff check .
uv run pytest --cov=makeproxies.media --cov=makeproxies.transcode --cov-fail-under=80
```

Run the integration test with the rest of the suite; it generates a tiny media
fixture at test time and does not require committed video assets. Hardware
encoders are deliberately not exercised in CI because runners do not reliably
provide the required GPUs.

Build and smoke-test the local executable with:

```bash
uv run python build.py
uv run python scripts/smoke_package.py
```

The generated `build/` and `dist/` directories are disposable build outputs;
do not edit them.

## Change guidelines

- Keep CLI behaviour and README documentation aligned. In particular,
  `--dry-run` must print the FFmpeg command and must not create output files or
  output folders (writing logs is expected).
- Keep `makeproxies.__version__` and `project.version` in `pyproject.toml` in
  sync. The test suite enforces this.
- Add or update tests whenever changing metadata handling, output naming,
  encoder selection, or generated FFmpeg arguments.
- Preserve the CPU fallback for every platform. Hardware availability reported
  by FFmpeg is not a guarantee that a specific editing machine can use it.
- The packaged application resolves bundled LUTs through
  `resources.bundled_resource`; do not replace `build.py` with a bare
  PyInstaller command that omits the LUT data.
- Keep source changes formatted with Ruff and do not commit generated binaries,
  logs, or test media.
