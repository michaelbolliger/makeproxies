# Makeproxies 0.3.0-beta

Makeproxies converts MXF, MP4 and MOV footage into 720p or 1080p MP4 editing proxies. The Go beta runs on macOS, Windows and Linux and includes a full-screen terminal interface.

## Install and run

Download the archive for your platform from GitHub Releases. Install FFmpeg and FFprobe separately. Makeproxies searches absolute directories on PATH first, then checks beside its executable. On Unix it rejects world-writable executables and tools whose immediate installation directory is world-writable. The batch log shows the resolved paths. Choose a build with `libx265` for the default HEVC CPU fallback and `libx264` for H.264. [FFmpeg downloads](https://ffmpeg.org/download.html)

On macOS, install a build with the `scale_vt` filter, VideoToolbox video encoders and the AudioToolbox AAC encoder (`aac_at`). Homebrew provides `ffmpeg-full`. [Homebrew formula](https://formulae.brew.sh/formula/ffmpeg-full)

```sh
./makeproxies --tui
./makeproxies --root-input "./camera-card" --output "./proxies" --dry-run
./makeproxies --root-input "./camera-card" --output "./proxies"
```

In PowerShell, use `./makeproxies.exe`. Launching the app in a terminal without arguments opens the full interface. Pass `--tui` with CLI options to prefill the settings.

## Using the terminal interface

Move with ↑ and ↓ or Tab. Press Enter to open a browser or change a setting. Each row also has a shortcut.

**Drag and drop from Finder on macOS.** Highlight **Source** or **Output**, or press **1** or **3** to open its browser. Drag one item into the terminal window, then press **Enter** to use the path or **Esc** to cancel. The active row or browser determines which path changes. Source accepts a folder or a single MP4, MXF or MOV clip. Output accepts an existing folder.

1. Press **1** to browse for an MP4, MXF, MOV or source folder. Enter opens folders. Select **Use this folder** to process the current directory. Press **2** to include subfolders.
2. Press **3** to choose the output directory. Press **n** and enter a name for a new folder. Makeproxies creates it when it starts encoding.
3. Press **s** to switch between 720p and 1080p. Press **x** to choose how to read Sony X-OCN. Use **4–9** to configure the codec, video pipeline, existing files, overlays, Sony LUT processing and date folders. Press **l** (lowercase L) to choose a custom `.cube` or restore automatic lookup. Press **0** to edit the filename suffix.
4. Press **j** to enter `auto` or a job limit from 1 to 16. Press **g** to choose a log folder or **v** to toggle verbose logging.
5. Press **r** to start. The upper bar combines progress across the batch. Each active clip has a progress bar with speed and estimated time remaining when available. The stage indicators show the selected pipeline. **VT** means VideoToolbox and **AT** means AudioToolbox.
6. Press **d** to toggle the detailed log. Use the arrows or Page Up and Page Down to scroll. Press **Esc** on the progress screen to cancel the batch. Completed proxies stay in place. After a run, press **Enter** to return to settings or **q** to quit.

Use `--dry-run` or `-n` on the command line to print planned FFmpeg commands without creating proxies or output directories. Dry runs still write logs outside the output folder. This flag takes precedence over `--tui`.

In any browser, **←** goes up a folder, **~** jumps home, **g** accepts a typed or pasted path and **Esc** goes back. Relative paths start in the displayed folder. On Windows, use **g** to switch drives. In a text field, **Ctrl+U** clears the value.

## Parallel jobs and logs

```sh
./makeproxies --root-input ./camera-card --output ./proxies --jobs 2 --overwrite rename
./makeproxies --input clip.mxf --log-dir ./reports --verbose
```

- The default `--jobs auto` uses one job for CPU encoding. With hardware encoding and at least four available cores it uses two. Apple Silicon Macs with at least 12 available cores use up to four for 720p with overlays off. Set `--jobs N` or `-j N` to override the limit, for example `-j 1` for slow storage.
- Makeproxies probes up to four clips in parallel and reserves names in discovery order. It divides the thread budget across jobs and runs one software video fallback at a time. In explicit CPU mode, concurrent encodes are limited to one per four available cores, with a minimum of one.
- Automatic logs go to `Makeproxies/logs/YYYYMMDD_HHMMSS/makeproxies.log` in your user cache directory (`~/Library/Caches` on macOS). Runs starting in the same second get separate folders. Normal runs remove automatic logs older than 14 days. Older logs beside the executable stay untouched. The TUI keeps up to 1,024 recent lines. Open the log file for the full history.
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

For footage marked interlaced, Makeproxies uses `yadif_videotoolbox` when available or software `yadif` in auto and CPU modes. Both produce one progressive frame per input frame. Strict hardware mode requires the VideoToolbox filter for interlaced footage.

Auto mode checks advertised hardware encoders with a test frame when the FFmpeg build provides the color source. The app caches the feature list until FFmpeg changes and successful device checks for five minutes in the same session. Dry runs skip device checks.

If a clip needs software decoding, Makeproxies can upload frames to VideoToolbox for scaling and encoding. A video retry keeps working AudioToolbox stages. Hardware support depends on the source, Mac and FFmpeg build.

```sh
./makeproxies --input clip.mp4 --output proxies --mode hardware
./makeproxies --input clip.mxf --output proxies --mode auto --no-overlays
```

## Output safety

Makeproxies writes to a private staging directory in the destination folder. It checks for hard-link support before encoding in skip and rename modes. Date folders and final output files must not be symlinks. Use a destination you control.

FFmpeg stops on decoding errors or after two minutes without progress. FFprobe checks each staged proxy for readable video, codec, dimensions, field order, expected audio and timecode. It checks the frame count and video duration when the source provides them. Failed checks leave existing proxies in place. Skip mode trusts existing files, so use overwrite to regenerate a suspect proxy.

## Proxy options

- Choose `--resolution 720p` (1280×720, default) or `--resolution 1080p` (1920×1080). VideoToolbox targets 4 Mb/s and 8 Mb/s respectively. Switching resolution keeps the filename. Use separate output folders or a suffix such as `--suffix _1080p` to keep both sizes.
- HEVC is the default. Use `--codec h264` for H.264. The software filter path preserves aspect ratio and adds black padding where necessary.
- Audio streams are mixed to mono by FFmpeg and delivered as two-channel AAC. On macOS, Makeproxies uses AudioToolbox decoders for supported source audio and `aac_at` for encoding whenever the FFmpeg build provides them. Other codecs and builds use FFmpeg’s default audio codecs as needed. If AudioToolbox fails, Makeproxies retries the same video pipeline with FFmpeg audio. AudioToolbox selection is independent of video mode. Video-only clips remain video-only. The MP4 preserves usable timecode and creation time.
- On macOS, proxies default to a clean picture. Press **7** or use `--overlays` to show the clip name and timecode. On Windows and Linux, overlays default to on. They require FFmpeg’s `drawtext` filter. Use `--no-overlays` to disable them.
- Use `--input` for a clip or one directory level and `--root-input` to recurse. With no paths specified, CLI batches use `input/` and `output/` relative to the current directory.
- Use `--overwrite skip` (default), `--overwrite rename` for numbered filenames, or `--overwrite overwrite` to replace existing proxies after encoding. The first two modes use hard links to publish finished files without clobbering another process's output and need a filesystem that supports them. Use `--suffix _Proxy` to change output names.
- Turn on **Date folders** with **9** or use `--sort-by-date` to save proxies under `YYYY-MM-DD/`. Makeproxies prefers the camera’s local QuickTime date, then the original creation time, creation time, date and embedded modification date (common in MXF). It keeps the calendar day as recorded. If none is usable, it uses the source file’s modification date in your computer’s local time zone and logs the fallback.

## Sony Cinema Line

| Camera | Internal recordings | Video path |
| --- | --- | --- |
| [FX3](https://helpguide.sony.net/ilc/2210/v1/en/print.html) | XAVC S, S-I including DCI 4K, HS | FFmpeg AVC or HEVC |
| [FX5](https://helpguide.sony.net/ilc/2630/v1/en/contents/project.html) | XAVC S-I, S-L and HS-L including 4:2:2 and 4:2:0 | FFmpeg AVC or HEVC |
| FX5 | X-OCN LT, C1 and C2 in MXF | Resolve Studio or matching S03 video |
| [FX6](https://pro.sony/support/res/manuals/5024/c3bfbc891ee0f149e46d142754fd6aa7/50244581M.pdf) | XAVC-I and XAVC-L | FFmpeg AVC |

FFmpeg handles compatible MOV intermediates such as ProRes. Support depends on the installed decoders. External recorder RAW formats and separate WAV files are outside this matrix.

### FX5 X-OCN

Select the original MXF. Use **x** to switch between **off** (default, report an error for X-OCN), **Resolve** and **S03**. This choice only affects recognized X-OCN originals.

```sh
./makeproxies --input A001.mxf --x-ocn resolve --resolution 1080p --output ./proxies
./makeproxies --root-input ./CINEROOT --x-ocn s03 --resolution 720p --output ./proxies
```

**Resolve** develops the original RAW image. Start [DaVinci Resolve Studio](https://documents.blackmagicdesign.com/SupportNotes/DaVinci_Resolve_21_Supported_Codec_List.pdf) with FX5 support and ProRes 422 LT export. Set **Preferences → System → General → External scripting** to **Local**. Use a local library, save and close your projects, and leave Resolve idle at the project manager or an empty Untitled Project. Choose **auto** for the video pipeline. Strict VideoToolbox mode cannot develop X-OCN.

Makeproxies runs an embedded Lua script via Resolve's installed `fuscript`. It creates a temporary project per clip, fits the full frame into the selected dimensions, renders a video-only ProRes LT file in the system temporary directory and removes the project. Keep enough free space for the intermediate and avoid editing in Resolve during the batch. Resolve renders one clip at a time. FFmpeg can encode the previous clip concurrently. Dry runs print the proposed steps with a placeholder MOV path and leave Resolve untouched.

**S03** uses the [in-camera proxy](https://helpguide.sony.net/ilc/2630/v1/en/contents/proxy_shooting.html) without opening Resolve. For `A001.mxf`, keep `A001S03.mp4` alongside it or in the card's `Sub` folder. The frame count and rate must match, as must timecodes when available. A recursive scan processes a matched pair once. S03 uses a previously compressed image and cannot recover RAW detail.

Both paths use the original MXF audio, timecode and camera-local creation date when available. The image comes from Resolve's RAW settings or the camera proxy, so Makeproxies skips the additional Sony LUT on these paths. It checks frame count, frame rate, dimensions and codec before publishing. The Resolve path was tested on macOS with Studio 21.2.2 and FX5 LT and C1 originals. C2 has metadata test coverage only. Makeproxies does not distribute the [Sony RAW SDK](https://pro.sony/s3/2026/10/28072308/Sony_X-OCN_WhitePaper_v3.1.pdf#page=22).

### Optional Sony s709 LUTs

Place Sony's `SL3SG3Ctos709.cube` for S-Gamut3.Cine and `SL3SG3tos709.cube` for S-Gamut3 in `lut/` beside the executable. Use `--lut-file FILE` for a LUT elsewhere or `--no-lut` to disable processing. Makeproxies skips scanning for profile markers when no LUT is installed or selected. It validates each matching LUT once per batch with FFmpeg. Use a regular `.cube` file up to 128 MiB. [Sony s709 resources](https://pro.sony/de_CH/product-resources/knowledge-panel/s709-monitor-look-white-paper)

## Build and test

```sh
go test -short ./...
go test -race -cover ./...
go vet ./...
go build -trimpath -o dist/makeproxies ./cmd/makeproxies
```

Use Go 1.23 or later. The short suite includes simulated terminal input and file browsing. GitHub Actions runs it on macOS, Windows and Linux. The full suite generates test footage with FFmpeg and exercises CPU conversion through the CLI and TUI. Linux CI runs this suite with race detection before release builds.

To test a real X-OCN original, prepare Resolve Studio as described above. This optional test performs a dry run and a full 1080p conversion using temporary storage.

```sh
MAKEPROXIES_TEST_XOCN="/path/to/clip.mxf" go test -count=1 -run TestResolveOriginal -v ./cmd/makeproxies
```

## License

Copyright © 2026 Michael Bolliger

You may redistribute and modify Makeproxies under the [GNU General Public License](LICENSE), version 3 or any later version published by the Free Software Foundation (`GPL-3.0-or-later`). Makeproxies comes without warranty.

Starting with 0.3.0-beta, each release includes a `makeproxies-source.tar.gz` archive with the Go source, dependencies and build workflow. Extract it and run `go build -mod=vendor -trimpath -o dist/makeproxies ./cmd/makeproxies` to build offline with Go installed.

FFmpeg, FFprobe, Go dependencies and Sony LUTs retain their respective licenses.
