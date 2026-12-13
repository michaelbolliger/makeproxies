# Makeproxies 0.3.0-beta

Makeproxies converts MXF and MP4 camera footage into 1280×720 editing proxies. The Go beta runs on macOS, Windows and Linux and includes a full-screen terminal interface.

## Install and run

Download the archive for your platform from GitHub Releases. Install FFmpeg and FFprobe separately or place both executables beside Makeproxies. Makeproxies checks that directory first and then searches PATH. Choose a build with `libx265` for the default HEVC CPU fallback and `libx264` for H.264. [FFmpeg downloads](https://ffmpeg.org/download.html)

On macOS, install a build with the `scale_vt` filter, VideoToolbox video encoders and the AudioToolbox AAC encoder (`aac_at`). Homebrew provides `ffmpeg-full`. [Homebrew formula](https://formulae.brew.sh/formula/ffmpeg-full)

```sh
./makeproxies --tui
./makeproxies --root-input "./camera-card" --output "./proxies" --dry-run
./makeproxies --root-input "./camera-card" --output "./proxies"
```

In PowerShell, use `./makeproxies.exe`. Launching the app in a terminal without arguments opens the full interface. Pass `--tui` with CLI options to prefill the settings.

## Using the terminal interface

Move with ↑ and ↓ or Tab. Press Enter to open a browser or change a setting. Each row also has a shortcut.

1. Press **1** to browse for an MP4, MXF or source folder. Enter opens folders. Select **Use this folder** to process the current directory. Press **2** to include subfolders.
2. Press **3** to choose the output directory. Press **n** and enter a name for a new folder. Makeproxies creates it when it starts encoding.
3. Use **4–9** to configure the codec, video pipeline, existing files, overlays, Sony LUT processing and date folders. Press **l** (lowercase L) to choose a custom `.cube` or restore automatic lookup. Press **0** to edit the filename suffix.
4. Press **j** to enter the number of parallel jobs. Press **g** to choose a log folder or **v** to toggle verbose logging.
5. Press **r** to start. The upper bar combines progress across the batch. Each active clip has a progress bar with speed and estimated time remaining when available. The stage indicators show the selected pipeline. **VT** means VideoToolbox and **AT** means AudioToolbox.
6. Press **d** to toggle the detailed log. Use the arrows or Page Up and Page Down to scroll. Press **Esc** on the progress screen to cancel the batch. Completed proxies stay in place. After a run, press **Enter** to return to settings or **q** to quit.

Use `--dry-run` or `-n` on the command line to print planned FFmpeg commands without creating proxies or output directories. Dry runs still write logs outside the output folder. This flag takes precedence over `--tui`.

In any browser, **←** goes up a folder, **~** jumps home, **g** accepts a typed or pasted path and **Esc** goes back. Relative paths start in the displayed folder. On Windows, use **g** to switch drives. In a text field, **Ctrl+U** clears the value.

## Parallel jobs and logs

```sh
./makeproxies --root-input ./camera-card --output ./proxies --jobs 2 --overwrite rename
./makeproxies --input clip.mxf --log-dir ./reports --verbose
```

- `--jobs N` or `-j N` limits simultaneous conversions. The default is one. Clips reserve names in discovery order, so numbered names stay predictable even when conversions finish out of order.
- Each batch writes `logs/YYYYMMDD_HHMMSS/makeproxies.log` beside the executable. Runs starting in the same second get separate folders. Normal runs with automatic logging remove default logs older than 14 days.
- `--log-dir DIR` appends to `DIR/makeproxies.log`. In the log browser, **n** sets a new folder and **a** restores automatic logging. The details screen shows the current log path.
- `--verbose` includes probe metadata and FFmpeg commands in the file log.
- `--clear-all-logs` clears default Makeproxies logs and exits. In settings, press **c** and confirm with **y**. Cleanup leaves custom log folders and unrelated files alone.

## Video pipelines

| Mode | Behavior |
| --- | --- |
| `auto` | Prefers VideoToolbox on macOS, NVENC or QSV on Linux and NVENC, QSV or AMF on Windows. Retries with software video when needed. |
| `hardware` | Requires VideoToolbox decode, scaling and encode on macOS. Disables overlays. Incompatible sources and jobs requiring padding or a LUT are reported as failures. |
| `cpu` | Uses software video decoding, filtering and encoding. Also available as `--cpu`. |

On macOS, compatible 16:9 clips can stay in `videotoolbox_vld` from decoding through `scale_vt` and encoding. The app uses `transpose_vt` for supported rotations. For padding, overlays or a Sony LUT, it scales first on VideoToolbox and transfers the smaller frames to software filters. HEVC uses the Main profile for 8-bit proxies, including when the source is 10-bit.

In auto mode, if the source requires software decoding, Makeproxies can upload frames to VideoToolbox for scaling and encoding. If hardware scaling or encoding fails, it tries the available stages separately before falling back to CPU video. Hardware support depends on the source, Mac and FFmpeg build.

```sh
./makeproxies --input clip.mp4 --output proxies --mode hardware
./makeproxies --input clip.mxf --output proxies --mode auto --no-overlays
```

## Proxy options

- HEVC is the default. Use `--codec h264` for H.264. The software filter path preserves aspect ratio and adds black padding where necessary.
- Audio streams are mixed to mono by FFmpeg and delivered as two-channel AAC. On macOS, Makeproxies uses AudioToolbox decoders for supported source audio and `aac_at` for encoding whenever the FFmpeg build provides them. Other codecs and builds use FFmpeg’s default audio codecs as needed. If AudioToolbox fails, Makeproxies retries the same video pipeline with FFmpeg audio. AudioToolbox selection is independent of video mode. Video-only clips remain video-only. The MP4 preserves usable timecode and creation time.
- On macOS, proxies default to a clean picture. Press **7** or use `--overlays` to show the clip name and timecode. On Windows and Linux, overlays default to on. They require FFmpeg’s `drawtext` filter. Use `--no-overlays` to disable them.
- Use `--input` for a clip or one directory level and `--root-input` to recurse. With no paths specified, CLI batches use `input/` and `output/` relative to the current directory.
- Use `--overwrite skip` (default), `--overwrite rename` for numbered filenames, or `--overwrite overwrite` to replace existing proxies after encoding. The first two modes use hard links to publish finished files without clobbering another process's output and need a filesystem that supports them. Use `--suffix _Proxy` to change output names.
- Turn on **Date folders** with **9** or use `--sort-by-date` to save proxies under `YYYY-MM-DD/`. Makeproxies prefers the camera’s local QuickTime date, then the original creation time, creation time, date and embedded modification date (common in MXF). It keeps the calendar day as recorded. If none is usable, it uses the source file’s modification date in your computer’s local time zone and logs the fallback.

### Optional Sony s709 LUTs

Place Sony's `SL3SG3Ctos709.cube` for S-Gamut3.Cine and `SL3SG3tos709.cube` for S-Gamut3 in `lut/` beside the executable or in the current directory. Makeproxies detects the source profile from embedded markers. Use `--lut-file FILE` to override the lookup for matching footage, or `--no-lut` to disable it. [Sony s709 resources](https://pro.sony/de_CH/product-resources/knowledge-panel/s709-monitor-look-white-paper)

## Build and test

```sh
go test -short ./...
go test -race -cover ./...
go vet ./...
go build -trimpath -o dist/makeproxies ./cmd/makeproxies
```

Use Go 1.23 or later. The short suite includes simulated terminal input and file browsing. GitHub Actions runs it on macOS, Windows and Linux. The full suite generates test footage with FFmpeg and exercises CPU conversion through the CLI and TUI. Linux CI runs this suite with race detection before release builds.

## License

Copyright © 2026 Michael Bolliger

You may redistribute and modify Makeproxies under the [GNU General Public License](LICENSE), version 3 or any later version published by the Free Software Foundation (`GPL-3.0-or-later`). Makeproxies comes without warranty.

Starting with 0.3.0-beta, each release includes a `makeproxies-source.tar.gz` archive with the Go source, dependencies and build workflow. Extract it and run `go build -mod=vendor -trimpath -o dist/makeproxies ./cmd/makeproxies` to build offline with Go installed.

FFmpeg, FFprobe, Go dependencies and Sony LUTs retain their respective licenses.
