# Makeproxies – Codex Guide

Makeproxies is a cross-platform Go CLI and terminal interface for converting
MXF and MP4 camera footage to 1280×720 MP4 editing proxies. It uses tcell for
the terminal interface and runs FFmpeg and FFprobe as external processes.

## Code layout

The application and tests live in `cmd/makeproxies/`.

- `main.go` handles CLI options, input discovery and output naming.
- `batch.go` manages parallel jobs, reservations, FFmpeg retries and publication.
- `logging.go` handles per-batch logs, custom log folders and retention.
- `media.go` probes metadata and detects Sony S-Log3 and S-Gamut3 markers.
- `pipeline.go` selects codecs and builds FFmpeg commands.
- `tui.go`, `browser.go`, `screen.go` and `jobs.go` handle keyboard input,
  file browsing, rendering and per-clip progress.
- `.github/workflows/main.yml` tests the CLI and terminal interface, builds
  platform binaries and packages tagged releases with source and licenses.

## Development workflow

Use Go 1.23 or later. Install FFmpeg with libx264 and libx265 and put both
FFmpeg and FFprobe on PATH to run the integration tests. The full suite
generates its own media. CI uses CPU encoding and simulated terminal input.

```sh
gofmt -l cmd
go mod tidy -diff
go mod verify
go vet ./...
go test -short ./...
go test -race -cover ./...
CGO_ENABLED=0 go build -trimpath -o dist/makeproxies ./cmd/makeproxies
./dist/makeproxies --version
./dist/makeproxies --help
```

## Change guidelines

- Keep the CLI, TUI and README aligned. The version constant in `main.go`
  must match the release tag without the initial v.
- Preserve dry runs. Print the planned FFmpeg commands and write logs outside
  the output folder. Do not create proxy files or output directories.
- Reserve sources and planned destinations before parallel encodes. Publish
  only completed files and respect late destination collisions.
- Keep automatic CPU fallback on every platform. Hardware availability in
  FFmpeg does not guarantee support for a particular clip or device.
- Update tests for changes to metadata, output naming, encoder selection,
  FFmpeg arguments, concurrency, logging or terminal interactions.
- Format Go source with gofmt. Keep generated binaries, logs, local Sony LUTs
  and test media out of version control.
