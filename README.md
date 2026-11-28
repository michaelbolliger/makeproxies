# Makeproxies

Makeproxies converts MXF and MP4 camera footage into 1280×720 editing proxies on macOS, Windows and Linux. Point the CLI at one clip, a folder or a camera card.

## Quick start

1. Open **Releases** on the project's GitHub page and download the archive for your computer. Extract it into a writable folder. The archive contains `makeproxies` on macOS/Linux or `makeproxies.exe` on Windows. For an older release with only a raw executable, rename it to that name. On macOS/Linux, give the raw file execute permission with `chmod +x ./makeproxies`.
2. Install FFmpeg and FFprobe. Makeproxies looks for each tool on your `PATH` first, then beside the downloaded executable. A full FFmpeg build with `libx264` supports H.264 CPU encoding. For H.265 CPU encoding, it also needs `libx265`. [FFmpeg downloads](https://ffmpeg.org/download.html)
3. Open a terminal in the extracted folder. Replace `./camera-card` below with your footage folder. Preview the batch, then run the conversion. In PowerShell, use `./makeproxies.exe` in place of `./makeproxies`.

```sh
./makeproxies --root-input "./camera-card" --output "./proxies" --dry-run
./makeproxies --root-input "./camera-card" --output "./proxies"
```

A clip named `A001.mxf` produces `./proxies/A001.mp4`. To convert just one clip, use `--input "./camera-card/A001.mxf"`. For a batch that contains clips with the same filename stem, add `--overwrite rename` to keep them all.

| Computer | Release archive |
| --- | --- |
| macOS, Apple silicon | `makeproxies-macos-arm64.tar.gz` |
| Windows, Intel or AMD x64 | `makeproxies-windows-x64.zip` |
| Windows, ARM64 | `makeproxies-windows-arm64.zip` |
| Linux, Intel or AMD x64 | `makeproxies-linux-amd64.tar.gz` |
| Linux, ARM64 | `makeproxies-linux-arm64.tar.gz` |

For macOS with Homebrew, `brew install ffmpeg-full` installs both tools. In the terminal you use for conversion, run `export PATH="$(brew --prefix ffmpeg-full)/bin:$PATH"` to select this build. [Homebrew formula](https://formulae.brew.sh/formula/ffmpeg-full)

On Windows x64 with WinGet, run `winget install --id Gyan.FFmpeg --exact`, then open a new terminal. On Ubuntu, run `sudo apt update && sudo apt install ffmpeg`. For a PATH installation, verify both tools with `ffmpeg -version` and `ffprobe -version`. [WinGet package](https://github.com/microsoft/winget-pkgs/tree/master/manifests/g/Gyan/FFmpeg)

### Run from source

To run from a source checkout, install uv and put FFmpeg and FFprobe on your `PATH`. The checkout specifies Python 3.15. [uv installation](https://docs.astral.sh/uv/getting-started/installation/)

```sh
uv python install
uv run --locked main.py --help
uv run --locked main.py --input "./clip.mxf" --output "./proxies"
```

## What the proxy contains

- Both video codecs produce 8-bit 4:2:0 proxies. Video fits a 1280×720 frame with square pixels and black padding as needed. H.264 is the default. Use `--codec hevc` for H.265.
- All audio streams are mixed to mono and delivered as two-channel AAC. A video-only source produces a video-only proxy.
- The proxy preserves usable source timecode and creation time. When FFmpeg includes `drawtext`, the picture also shows the clip name and running timecode (or `UNKNOWN` when unavailable). Use `--no-overlays` for a clean picture.
- Matching Sony S-Log3 footage can be converted to the s709 look using the LUTs below.
- Makeproxies tries VideoToolbox on macOS, NVENC or QSV on Linux, and NVENC, QSV or AMF on Windows when FFmpeg lists those encoders. A failed hardware encode is retried on the CPU. Use `--cpu` to select software encoding from the start.

### Optional Sony s709 setup

Download the [s709 cubes from Sony](https://pro.sony/de_CH/product-resources/knowledge-panel/s709-monitor-look-white-paper). Put the appropriate file in a `lut/` folder beside the executable, or in `<checkout>/lut/` when running from source.

| Source profile | LUT filename |
| --- | --- |
| S-Log3 / S-Gamut3.Cine | `SL3SG3Ctos709.cube` |
| S-Log3 / S-Gamut3 | `SL3SG3tos709.cube` |

Makeproxies looks for embedded profile markers near the start and end of each clip and applies the corresponding LUT to the proxy. Marker availability varies by camera and recording format. If the profile is detected and the LUT is missing, Makeproxies prints a warning and continues without colour conversion. Use `--lut-file FILE` to override the lookup for matching footage, or `--no-lut` to skip the profile scan and colour conversion.

The release workflow builds the executable without Sony LUT files. A local build includes any of the named LUTs present in `<checkout>/lut/` at build time.

## Batch behavior

Use `--input PATH` for one clip or one directory level, or `--root-input DIR` to include subdirectories. With neither option, Makeproxies uses an `input/` folder beside the script or binary and creates it if needed on a normal run. The default output is `output/` beside the script or binary. Paths you pass explicitly are relative to your current directory unless they are absolute.

The proxy defaults to the source filename stem plus `.mp4`. Outputs share a single directory unless you use `--sort-by-date`, which places clips with usable creation dates in `YYYY-MM-DD/` folders. Use `--suffix _Proxy` to distinguish proxies by name. When the output directory is a subfolder of the input directory, recursive discovery skips its contents.

| Option | Effect |
| --- | --- |
| `--overwrite skip` | Leave existing output in place (default). On a normal run without date sorting, a known destination can be skipped before probing the source. |
| `--overwrite rename` | Add `-1`, `-2`, and so on to keep both clips. Useful for cards with reused clip names. |
| `--overwrite overwrite` | Replace an existing proxy after successful encoding. Source files and other jobs in the same batch are protected. |
| `--dry-run` / `-n` | Show the FFmpeg command planned for each eligible clip. Clips that FFprobe cannot read or that have no video stream count as failures. The command uses PowerShell syntax on Windows and POSIX shell syntax on macOS/Linux. Logs are still written. |
| `--log-dir DIR` | Choose where to write `makeproxies.log`. Default logs use timestamp folders under `logs/` beside the app. |
| `--verbose` | Include probe metadata in the log. |
| `--clear-all-logs` | Delete the default `logs/` directory and exit. |

If another process creates the destination during encoding, `skip` keeps that file and `rename` saves the finished proxy under the next available name.

A normal batch runs one FFmpeg process at a time. For a long batch, try `--jobs 2` on representative clips and compare total elapsed time with `--jobs 1`. Workers share disk bandwidth, CPU cores and any hardware encoder, so the fastest setting depends on the workstation and storage.

Run `--help` for all flags and `--version` to identify your build. The terminal summary counts converted, skipped, and failed clips. An unsupported file passed to `--input` or a failed conversion returns a nonzero exit code. A directory with no supported clips exits successfully.

## Development

```sh
uv sync --locked --all-groups
uv run ruff format --check .
uv run ruff check .
uv run pytest --cov=makeproxies.media --cov=makeproxies.transcode --cov-fail-under=80
uv run python build.py
uv run python scripts/smoke_package.py
```

The build writes a single executable to `dist/`. Tests use generated media, and GitHub Actions builds and smoke tests the release binaries. GPU encoding and relinking in a specific video editor should be checked on the target workstation with a short clip.

## License

Makeproxies code is available under the [MIT License](LICENSE). Sony supplies its LUTs under its own terms.
