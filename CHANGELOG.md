# Changelog

All notable changes to this project are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and
this project uses [Semantic Versioning](https://semver.org/).

## [Unreleased]

- Set Source and Output in the terminal interface by dragging a clip or folder from Finder.

## [0.3.0-beta]

- Check every new proxy before publication. Stop on corrupt inputs, invalid LUTs and stalled encodes. Keep existing proxies intact on failure.
- Default to automatic job limits, overlap metadata reads with conversion, budget CPU threads and cache FFmpeg capabilities. Skip Sony profile scans when no LUT is available.
- Prefer VideoToolbox deinterlacing on supported Macs. Retry failing audio and video stages independently.
- Use private staging directories, bound diagnostic memory, move automatic logs to the user cache and prefer tools on PATH. Automatic Sony LUT lookup now uses only the executable's adjacent `lut/` directory.
- Select 720p or 1080p proxies in the CLI and terminal interface. Accept MOV inputs alongside MP4 and MXF.
- Add optional FX5 X-OCN processing through Resolve Studio or a matched S03 camera proxy. Preserve source audio, timecode and local recording date when available.
- Complete the move to Go with parallel conversions, per-clip progress, persistent logs and log cleanup in the CLI and TUI.
- License Makeproxies under the GNU GPL version 3 or later (`GPL-3.0-or-later`).
- Rewrite the converter in Go and add a full-screen terminal interface for browsing clips, folders and LUTs, configuring jobs and monitoring or cancelling conversions. Show batch and clip progress, speed, estimated time left and per-clip results. Keep command previews available through CLI dry runs.
- Default to HEVC, with overlays off by default on macOS. Use VideoToolbox for supported decoding, rotation, scaling and encoding stages, including mixed hardware and software paths.
- Use AudioToolbox for supported audio decoding and AAC encoding on macOS, with FFmpeg audio fallback.
- Build standalone Go executables for macOS, Windows and Linux. Use external FFmpeg and FFprobe executables.

## [0.2.1] - 2026-11-28

- Ship archives that extract to the executable name used in the quick start. Packaged installs can use FFmpeg and FFprobe from PATH or beside the executable.
- Skip probing existing proxies on normal runs without date sorting. Reduce redundant Sony marker reads and skip the scan entirely with `--no-lut`.
- Reduce output planning time for large batches and honor skip or rename when another process creates the destination during encoding.
- Produce 8-bit 4:2:0 proxies with both video codecs. Handle paths beginning with a hyphen and format Windows command previews for PowerShell.
- Reject unreadable clips during dry runs and report unsupported input files and invalid output directories.

## [0.2.0] - 2026-11-28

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
