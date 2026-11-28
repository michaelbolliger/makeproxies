# Changelog

All notable changes to this project are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and
this project uses [Semantic Versioning](https://semver.org/).

## [0.2.0] (unreleased)

- Preserve source aspect ratio in a square pixel 1280×720 frame.
- Protect input clips and prevent collisions between workers. A failed encode leaves existing proxies intact.
- Retry failed hardware conversions on the CPU and support clean proxies with `--no-overlays`.
- Estimate progress without scanning every packet in clips without a frame count.
- Preserve the source creation timestamp in the standard MP4 metadata field as well as the existing custom field.
- Select the appropriate Sony look when the corresponding LUT is available. Continue without a colour transform when it is missing. Support punctuation in FFmpeg filter arguments.

## [0.1.1] - 2026-10-18

### Added

- `--version` command-line option.
- Automated unit, integration, and packaged-binary smoke-test coverage.
- Pull-request quality checks and tag-triggered binary release automation.

### Fixed

- The default LUT is now included in one-file PyInstaller builds.
- `--dry-run` now prints the generated FFmpeg command and does not create output
  directories or files.
- Linux now uses the available NVENC or QSV FFmpeg encoder when reported; all
  other systems fall back safely to CPU encoding.
- Existing-file renaming now retains the requested filename suffix.
- Failed conversions produce a non-zero process exit status and an accurate summary.

### Changed

- `exiftool` is no longer required because the application does not use it.
