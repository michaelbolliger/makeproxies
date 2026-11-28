# Makeproxies

**Batch convert MXF and MP4 camera footage into 720p editing proxies.**

Makeproxies is a command line tool for macOS, Windows, and Linux. Point it at a clip, a folder, or a camera card. It uses FFmpeg to create 1280×720 MP4 proxies, with H.264 by default and H.265 as an option. The original clips stay intact.

## Quick start

1. Install [FFmpeg](https://ffmpeg.org/download.html). Confirm that both `ffmpeg -version` and `ffprobe -version` work in your terminal. Choose an FFmpeg build with `libx264` for H.264 and `libx265` if you want H.265.
2. Download the binary for your platform from [GitHub Releases](https://github.com/michaelbolliger/makeproxies/releases). The binaries include Python and the app’s Python dependencies. FFmpeg and FFprobe are installed separately.
3. From the download folder, rename the binary to `makeproxies` (macOS/Linux) or `makeproxies.exe` (Windows). On macOS/Linux, run `chmod +x ./makeproxies`.

```sh
# Preview the batch without creating proxy files or folders
./makeproxies --root-input "./camera-card" --output "./proxies" --dry-run

# Convert the batch with two workers
./makeproxies --root-input "./camera-card" --output "./proxies" --jobs 2
```

In PowerShell, use `./makeproxies.exe` in the same examples. Release targets are macOS Apple silicon, Windows x64 and ARM64, and Linux x64 and ARM64. If your platform has no binary, run from source.

### Run from source

Install [uv](https://docs.astral.sh/uv/) and use Python 3.15 or newer. With FFmpeg on your PATH, run these commands from the checkout.

```sh
uv sync --locked
uv run main.py --help
uv run main.py --input "./clip.mxf" --output "./proxies" --cpu
```

## What the proxy contains

- **Video:** 1280×720, square pixels. Clips with a different aspect ratio are padded with black bars to fit. Use `--codec hevc` for H.265.
- **Audio:** Audio streams are mixed down to mono and delivered as two channel AAC. Clips without audio produce silent video files without an audio track.
- **Metadata:** Makeproxies copies supported source timecode and the source creation timestamp when present. Other camera metadata is generally omitted. With FFmpeg’s `drawtext` filter, the proxy displays the source filename and running timecode, or `UNKNOWN` if no usable timecode was found. Use `--no-overlays` for a clean image.
- **Colour:** Optional s709 colour conversion for Sony S-Log3 footage with S-Gamut3 or S-Gamut3.Cine markers.
- **Encoding:** FFmpeg’s reported encoders determine the first attempt. Makeproxies tries VideoToolbox on macOS, NVENC or QSV on Linux, and NVENC, QSV, or AMF on Windows. If the selected hardware encoder fails, it tries CPU encoding. Use `--cpu` to start with the CPU encoder.

### Optional Sony s709 setup

Download the [s709 cubes from Sony](https://pro.sony/de_CH/product-resources/knowledge-panel/s709-monitor-look-white-paper). Put the appropriate file in a `lut/` folder beside the executable, or at the root of the source checkout when running from source.

| Source profile | LUT filename |
| --- | --- |
| S-Log3 / S-Gamut3.Cine | `SL3SG3Ctos709.cube` |
| S-Log3 / S-Gamut3 | `SL3SG3tos709.cube` |

Makeproxies looks for embedded profile markers near the start and end of each clip and applies the corresponding LUT to the proxy. Marker availability varies by camera and recording format. If the profile is detected and the LUT is missing, Makeproxies prints a warning and continues without colour conversion. Use `--lut-file FILE` to override the lookup for matching footage, or `--no-lut` to disable colour conversion.

The public source and binaries are distributed without Sony LUT files.

## Batch behavior

Use `--input PATH` for one clip or one directory level, or `--root-input DIR` to include subdirectories. With neither option, Makeproxies uses an `input/` folder beside the script or binary and creates it if needed on a normal run. The default output is `output/` beside the script or binary. Paths you pass explicitly are relative to your current directory unless they are absolute.

The proxy defaults to the source filename stem plus `.mp4`. Outputs share a single directory unless you use `--sort-by-date`, which places clips with usable creation dates in `YYYY-MM-DD/` folders. Use `--suffix _Proxy` to distinguish proxies by name. Outputs within a scanned subfolder are excluded from input discovery.

| Option | Effect |
| --- | --- |
| `--overwrite skip` | Leave existing output in place. This is the default. |
| `--overwrite rename` | Add `-1`, `-2`, and so on to keep both clips. Useful for cards with reused clip names. |
| `--overwrite overwrite` | Replace an existing proxy after successful encoding. Source files and other jobs in the same batch are protected. |
| `--dry-run` / `-n` | Show the FFmpeg command planned for each eligible clip. Logs are still written. |
| `--log-dir DIR` | Choose where to write `makeproxies.log`. Default logs use timestamp folders under `logs/` beside the app. |
| `--verbose` | Include probe metadata in the log. |
| `--clear-all-logs` | Delete the default `logs/` directory and exit. |

Run `--help` for all flags and `--version` to identify your build. The terminal summary counts converted, skipped, and failed clips. Failed conversions return a nonzero exit code.

## Development

```sh
uv sync --locked --all-groups
uv run ruff format --check .
uv run ruff check .
uv run pytest --cov=makeproxies.media --cov=makeproxies.transcode --cov-fail-under=80
uv run python build.py
uv run python scripts/smoke_package.py
```

The build writes a one file executable to `dist/`. Tests use generated media, and GitHub Actions builds and smoke tests the release binaries. GPU encoding and relinking in a specific video editor should be checked on the target workstation with a short clip.

## License

Makeproxies code is available under the [MIT License](LICENSE). Sony supplies its LUTs under its own terms.
