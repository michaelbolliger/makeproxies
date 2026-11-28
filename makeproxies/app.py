"""Command-line orchestration for Makeproxies."""

import argparse
import datetime
import errno
import logging
import re
import shutil
import subprocess
import tempfile
import time
from collections.abc import Sequence
from concurrent.futures import ThreadPoolExecutor, as_completed
from contextlib import nullcontext, suppress
from pathlib import Path
from threading import Lock

from rich.console import Console, Group
from rich.live import Live
from rich.markup import escape
from rich.panel import Panel
from rich.progress import (
    BarColumn,
    Progress,
    SpinnerColumn,
    TaskID,
    TextColumn,
    TimeRemainingColumn,
)

from . import __version__
from .media import get_file_info
from .models import JobResult, OutputPlan, VideoMetadata
from .resources import (
    DEFAULT_INPUT_DIR,
    DEFAULT_OUTPUT_DIR,
    SCRIPT_DIR,
    media_tool,
    media_tool_env,
    sony_lut,
)
from .transcode import (
    build_ffmpeg_command,
    format_command,
    get_encoder,
    output_key,
    plan_output,
)

console = Console()
LOGGER = logging.getLogger(__name__)
SUPPORTED_EXTENSIONS = {".mxf", ".mp4"}
INVALID_INTEGER_MESSAGE = "must be an integer"
INVALID_JOBS_MESSAGE = "must be at least 1"
INVALID_SUFFIX_MESSAGE = "must contain only characters allowed in a filename"


class BatchOutputs:
    """Reserve destinations across workers, including during a dry run."""

    def __init__(self, sources: list[Path]) -> None:
        self._reserved = {output_key(path) for path in sources}
        self._lock = Lock()

    def plan(
        self,
        source: Path,
        directory: Path,
        metadata: VideoMetadata,
        *,
        sort_by_date: bool,
        suffix: str,
        overwrite_mode: str,
    ) -> OutputPlan:
        with self._lock:
            output = plan_output(
                source,
                directory,
                metadata,
                sort_by_date=sort_by_date,
                suffix=suffix,
                overwrite_mode=overwrite_mode,
                reserved=self._reserved,
            )
            if not output.skipped:
                self._reserved.add(output_key(output.path))
            return output


def filename_suffix(value: str) -> str:
    if re.search(r'[<>:"/\\|?*\x00-\x1f]', value):
        raise argparse.ArgumentTypeError(INVALID_SUFFIX_MESSAGE)
    return value


def positive_int(value: str) -> int:
    """Validate a strictly positive worker count for argparse."""
    try:
        number = int(value)
    except ValueError as error:
        raise argparse.ArgumentTypeError(INVALID_INTEGER_MESSAGE) from error
    if number < 1:
        raise argparse.ArgumentTypeError(INVALID_JOBS_MESSAGE)
    return number


def build_parser() -> argparse.ArgumentParser:
    """Create the command-line parser without carrying out any work."""
    parser = argparse.ArgumentParser(
        description="Batch convert MXF and MP4 camera clips into 720p editing proxies."
    )
    parser.add_argument(
        "--version", action="version", version=f"%(prog)s {__version__}"
    )
    inputs = parser.add_mutually_exclusive_group()
    inputs.add_argument(
        "--input", type=Path, default=DEFAULT_INPUT_DIR, help="Input directory or file"
    )
    inputs.add_argument(
        "--root-input",
        type=Path,
        help="Recursive input directory (searches subfolders)",
    )
    parser.add_argument(
        "--sort-by-date",
        action="store_true",
        help="Sort output files into subfolders by original creation date (YYYY-MM-DD)",
    )
    parser.add_argument(
        "--output", type=Path, default=DEFAULT_OUTPUT_DIR, help="Output directory"
    )
    parser.add_argument(
        "--lut-file", type=Path, help="Path to a LUT for matching Sony footage"
    )
    parser.add_argument("--no-lut", action="store_true", help="Disable LUT application")
    parser.add_argument(
        "--no-overlays",
        action="store_true",
        help="Disable filename and timecode burn-ins",
    )
    parser.add_argument(
        "--overwrite",
        choices=["skip", "overwrite", "rename"],
        default="skip",
        help="What to do when an output file already exists (default: skip)",
    )
    parser.add_argument(
        "-j", "--jobs", type=positive_int, default=1, help="Number of parallel jobs"
    )
    parser.add_argument("--log-dir", type=Path, help="Log directory")
    parser.add_argument(
        "--dry-run",
        "-n",
        action="store_true",
        help="Print FFmpeg commands without creating output files or folders",
    )
    parser.add_argument(
        "--verbose", action="store_true", help="Enable verbose file logging"
    )
    parser.add_argument(
        "--clear-all-logs",
        action="store_true",
        help="Clear all application logs and exit",
    )
    parser.add_argument("--cpu", action="store_true", help="Force CPU encoding")
    parser.add_argument(
        "--codec",
        choices=["avc", "hevc"],
        default="avc",
        help="Video codec to use (default: avc)",
    )
    parser.add_argument(
        "--suffix",
        type=filename_suffix,
        default="",
        help="Suffix to append to output filenames",
    )
    return parser


def setup_logging(log_dir: Path, verbose: bool) -> Path:
    """Write detailed application logs without competing with the Rich interface."""
    log_dir.mkdir(parents=True, exist_ok=True)
    log_file = log_dir / "makeproxies.log"
    root_logger = logging.getLogger()
    root_logger.setLevel(logging.DEBUG if verbose else logging.INFO)
    file_handler = logging.FileHandler(log_file, encoding="utf-8")
    file_handler.setLevel(logging.DEBUG)
    file_handler.setFormatter(
        logging.Formatter("%(asctime)s - %(levelname)s - %(threadName)s - %(message)s")
    )
    root_logger.addHandler(file_handler)
    return log_file


def cleanup_old_logs(log_base_dir: Path, days: int = 14) -> None:
    """Remove timestamped log directories older than the retention period."""
    if not log_base_dir.exists():
        return
    cutoff = time.time() - days * 86400
    for item in log_base_dir.iterdir():
        if (
            item.is_dir()
            and re.fullmatch(r"\d{8}_\d{6}", item.name)
            and item.stat().st_mtime < cutoff
        ):
            try:
                shutil.rmtree(item)
                LOGGER.info("Removed expired log directory: %s", item)
            except OSError:
                LOGGER.exception("Unable to remove expired log directory: %s", item)


def check_filter(filter_name: str) -> bool:
    """Return whether this FFmpeg build exposes a named filter."""
    try:
        result = subprocess.run(
            [media_tool("ffmpeg"), "-hide_banner", "-filters"],
            env=media_tool_env(),
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="ignore",
            check=False,
        )
        return filter_name in result.stdout.split()
    except OSError:
        return False


def ensure_lut_file(lut_path: Path | None, no_lut: bool) -> bool:
    """Report a missing LUT clearly unless the user intentionally disabled it."""
    if no_lut or lut_path is None or lut_path.is_file():
        return True
    console.print(
        "[bold red]Required LUT file not found:[/bold red] "
        f"[yellow]{escape(str(lut_path))}[/yellow]\n"
        "Add a compatible .cube file, pass --lut-file, or use --no-lut."
    )
    return False


def discover_input_files(
    input_path: Path, recursive: bool, output_dir: Path | None = None
) -> list[Path]:
    """Find supported source files in deterministic order."""
    if input_path.is_file():
        return [input_path] if input_path.suffix.lower() in SUPPORTED_EXTENSIONS else []
    root = input_path.resolve()
    output = output_dir.resolve() if output_dir is not None else root
    exclude_output = output != root and output.is_relative_to(root)
    files = []

    def raise_walk_error(error: OSError) -> None:
        raise error

    for directory, subdirs, names in input_path.walk(on_error=raise_walk_error):
        if not recursive:
            subdirs.clear()
        elif exclude_output:
            subdirs[:] = [
                name for name in subdirs if (directory / name).resolve() != output
            ]
        for name in names:
            path = directory / name
            if path.suffix.lower() not in SUPPORTED_EXTENSIONS or not path.is_file():
                continue
            if (
                exclude_output
                and path.is_symlink()
                and path.resolve().is_relative_to(output)
            ):
                continue
            files.append(path)
    return sorted(files, key=lambda path: (str(path).casefold(), str(path)))


def _run_ffmpeg(
    command: list[str], progress: Progress, job_id: TaskID
) -> tuple[int, str]:
    # A file keeps stderr from filling a pipe while stdout streams progress.
    if LOGGER.isEnabledFor(logging.DEBUG):
        LOGGER.debug("FFmpeg command: %s", format_command(command))
    with (
        tempfile.TemporaryFile(mode="w+", encoding="utf-8", errors="replace") as stderr,
        subprocess.Popen(
            command,
            env=media_tool_env(),
            stdout=subprocess.PIPE,
            stderr=stderr,
            encoding="utf-8",
            errors="replace",
        ) as process,
    ):
        if process.stdout:
            for line in process.stdout:
                key, _, value = line.partition("=")
                if key.strip() == "frame" and value.strip().isdigit():
                    progress.update(job_id, completed=int(value.strip()))
        return_code = process.wait()
        stderr.seek(0)
        return return_code, stderr.read()


def _publish_proxy(staged: Path, destination: Path, overwrite: bool) -> None:
    if overwrite:
        staged.replace(destination)
        return
    try:
        destination.hardlink_to(staged)
        return
    except OSError as error:
        if error.errno not in {errno.EPERM, errno.ENOSYS, errno.ENOTSUP, errno.EINVAL}:
            raise
    # Filesystems such as exFAT lack hard links. Reserve the name exclusively
    # before replacing it, so another Makeproxies process cannot claim it.
    destination.touch(exist_ok=False)
    try:
        staged.replace(destination)
    except OSError:
        with suppress(OSError):
            destination.unlink()
        raise


def process_file(
    file_path: Path,
    output_dir: Path,
    lut_path: Path | None,
    use_lut: bool,
    encoder: str,
    overwrite_mode: str,
    dry_run: bool,
    job_id: TaskID,
    progress: Progress,
    verbose: bool,
    overlays_supported: bool,
    sort_by_date: bool,
    suffix: str,
    batch: BatchOutputs | None = None,
) -> JobResult:
    """Convert one source file and return a result instead of exiting the process."""
    label = escape(file_path.name)

    def next_output() -> OutputPlan:
        return (batch.plan if batch else plan_output)(
            file_path,
            output_dir,
            metadata,
            sort_by_date=sort_by_date,
            suffix=suffix,
            overwrite_mode=overwrite_mode,
        )

    def skip_output(path: Path) -> JobResult:
        progress.update(
            job_id,
            description=f"[yellow]Skipped[/yellow] {label}",
            completed=100,
            total=100,
        )
        LOGGER.info("Skipping existing file: %s", path)
        return JobResult(file_path, success=True, skipped=True)

    if overwrite_mode == "skip" and not sort_by_date and not dry_run:
        existing = output_dir / f"{file_path.stem}{suffix}.mp4"
        if existing.is_file():
            return skip_output(existing)

    progress.update(job_id, description=f"Probing {label}...")
    metadata = get_file_info(file_path, detect_profile=use_lut)
    if verbose:
        LOGGER.info("Metadata for %s: %s", file_path.name, metadata)
    output = next_output()
    if output.skipped:
        return skip_output(output.path)

    if metadata.frames > 0:
        progress.update(job_id, total=metadata.frames)

    if use_lut and lut_path is None and metadata.gamma == "s-log3":
        lut_path = sony_lut(metadata.color_primaries)
        if lut_path is not None and not lut_path.is_file():
            LOGGER.warning(
                "No s709 LUT for %s. Encoding without a colour transform.", file_path
            )
            console.print(
                f"{file_path.name}: matching Sony LUT unavailable. Encoding without a colour transform.",
                style="yellow",
                markup=False,
            )
            lut_path = None

    command = build_ffmpeg_command(
        file_path,
        output.path,
        metadata,
        lut_path=lut_path,
        use_lut=use_lut,
        encoder=encoder,
        overlays_supported=overlays_supported,
        overwrite=not dry_run or overwrite_mode == "overwrite",
    )
    if dry_run:
        command_text = format_command(command)
        console.print(
            f"DRY RUN: {command_text}", style="cyan", markup=False, soft_wrap=True
        )
        LOGGER.info("DRY RUN: %s", command_text)
        progress.update(
            job_id,
            description=f"[cyan]Dry run[/cyan] {label}",
            completed=metadata.frames or 100,
            total=metadata.frames or 100,
        )
        return JobResult(file_path, success=True)

    progress.update(job_id, description=f"[green]Processing[/green] {label}")
    LOGGER.info("Starting: %s -> %s", file_path, output.path)
    started = time.time()
    try:
        output.path.parent.mkdir(parents=True, exist_ok=True)
        with tempfile.TemporaryDirectory(
            prefix=".makeproxies-", dir=output.path.parent
        ) as stage:
            staged = Path(stage) / "proxy.mp4"
            command[-1] = str(staged.absolute())
            return_code, stderr_output = _run_ffmpeg(command, progress, job_id)
            if return_code and encoder not in {"libx264", "libx265"}:
                LOGGER.warning(
                    "%s failed for %s. Retrying on the CPU:\n%s",
                    encoder,
                    file_path,
                    stderr_output,
                )
                fallback = "libx265" if encoder.startswith("hevc") else "libx264"
                progress.update(
                    job_id,
                    completed=0,
                    description=f"[yellow]Retrying on CPU[/yellow] {label}",
                )
                command = build_ffmpeg_command(
                    file_path,
                    staged,
                    metadata,
                    lut_path=lut_path,
                    use_lut=use_lut,
                    encoder=fallback,
                    overlays_supported=overlays_supported,
                )
                return_code, stderr_output = _run_ffmpeg(command, progress, job_id)
            if return_code == 0:
                while True:
                    try:
                        _publish_proxy(
                            staged, output.path, overwrite_mode == "overwrite"
                        )
                        break
                    except FileExistsError:
                        if overwrite_mode == "skip":
                            if output.path.is_dir():
                                raise IsADirectoryError(output.path) from None
                            return skip_output(output.path)
                        if overwrite_mode != "rename":
                            raise
                        output = next_output()
    except OSError as error:
        LOGGER.exception("Unable to create proxy for %s", file_path)
        console.print(
            f"ERROR: {file_path.name}: {error}", style="bold red", markup=False
        )
        progress.update(job_id, description=f"[bold red]Error[/bold red] {label}")
        return JobResult(file_path, success=False)

    if return_code == 0:
        LOGGER.info("Finished: %s (%.1fs)", output.path, time.time() - started)
        progress.update(
            job_id,
            description=f"[bold green]Done[/bold green] {label}",
            completed=metadata.frames or 100,
            total=metadata.frames or 100,
        )
        return JobResult(file_path, success=True)

    LOGGER.error("FFmpeg failed for %s:\n%s", file_path, stderr_output)
    console.print(
        f"FFmpeg failed for {file_path.name}:\n{stderr_output}",
        style="bold red",
        markup=False,
    )
    progress.update(job_id, description=f"[bold red]Failed[/bold red] {label}")
    return JobResult(file_path, success=False)


def worker_wrapper(
    file_path: Path,
    output_dir: Path,
    lut_path: Path | None,
    use_lut: bool,
    encoder: str,
    overwrite_mode: str,
    dry_run: bool,
    progress: Progress,
    verbose: bool,
    overlays_supported: bool,
    sort_by_date: bool,
    suffix: str,
    batch: BatchOutputs,
) -> JobResult:
    """Create and clean up one Rich task around a conversion job."""
    task_id = progress.add_task(
        f"[grey]Pending[/grey] {escape(file_path.name)}", total=None
    )
    try:
        return process_file(
            file_path,
            output_dir,
            lut_path,
            use_lut,
            encoder,
            overwrite_mode,
            dry_run,
            task_id,
            progress,
            verbose,
            overlays_supported,
            sort_by_date,
            suffix,
            batch,
        )
    except Exception as error:
        LOGGER.exception("Unexpected error processing %s", file_path)
        console.print(
            f"ERROR: {file_path.name}: {error}", style="bold red", markup=False
        )
        return JobResult(file_path, success=False)
    finally:
        progress.remove_task(task_id)


def _make_progress_displays() -> tuple[Progress, Progress, Group]:
    overall_progress = Progress(
        TextColumn("[bold blue]{task.description}"),
        BarColumn(),
        TextColumn("{task.completed}/{task.total}"),
        TextColumn("({task.percentage:.0f}%)"),
        TimeRemainingColumn(),
    )
    job_progress = Progress(
        TextColumn("{task.description}"),
        BarColumn(),
        TextColumn("{task.completed}/{task.total}"),
        SpinnerColumn(),
    )
    group = Group(
        Panel(overall_progress, title="Overall Progress", border_style="blue"),
        Panel(job_progress, title="Jobs", border_style="green"),
    )
    return overall_progress, job_progress, group


def _run_batch(args: argparse.Namespace, logs_base: Path, log_file: Path) -> int:
    LOGGER.info("Makeproxies %s started. Logs at %s", __version__, log_file)

    input_path = args.root_input or args.input
    recursive = args.root_input is not None
    if recursive and not input_path.is_dir():
        console.print(
            f"--root-input requires an existing directory: {input_path}",
            style="bold red",
            markup=False,
        )
        return 1
    if not input_path.exists():
        if input_path == DEFAULT_INPUT_DIR:
            if args.dry_run:
                console.print(
                    f"Input directory would be created at {input_path}. Add files before running.",
                    style="yellow",
                    markup=False,
                )
            else:
                input_path.mkdir(parents=True, exist_ok=True)
                console.print(
                    f"Input directory created at {input_path}. Add files and run again.",
                    style="yellow",
                    markup=False,
                )
            return 0
        console.print(
            f"Input path does not exist: {input_path}", style="bold red", markup=False
        )
        return 1

    if not ensure_lut_file(args.lut_file, args.no_lut):
        return 1

    if input_path.is_file() and input_path.suffix.lower() not in SUPPORTED_EXTENSIONS:
        console.print(
            f"Unsupported input file: {input_path}. Choose an MXF or MP4 clip.",
            style="red",
            markup=False,
        )
        return 1
    if args.output.exists() and not args.output.is_dir():
        console.print(
            f"Output must be a directory: {args.output}", style="red", markup=False
        )
        return 1

    input_files = discover_input_files(input_path, recursive, args.output)
    if not input_files:
        console.print(
            f"No supported video files found in {input_path}",
            style="yellow",
            markup=False,
        )
        return 0

    missing_tools = [
        tool for tool in ("ffmpeg", "ffprobe") if not shutil.which(media_tool(tool))
    ]
    if missing_tools:
        console.print(
            f"Missing {', '.join(missing_tools)}. Install FFmpeg with FFprobe and add them to PATH, "
            "or place both tools beside the packaged Makeproxies executable.",
            style="bold red",
            markup=False,
        )
        return 1

    overlays_supported = not args.no_overlays and check_filter("drawtext")
    if not args.no_overlays and not overlays_supported:
        console.print(
            "[bold yellow]FFmpeg drawtext filter not found; burn-in overlays are disabled.[/bold yellow]"
        )

    try:
        encoder = get_encoder(args.codec, args.cpu)
    except RuntimeError as error:
        console.print(f"[bold red]{error}[/bold red]")
        return 1
    if not args.log_dir and not args.dry_run:
        cleanup_old_logs(logs_base)

    overall_progress, job_progress, progress_group = _make_progress_displays()
    overall_task = overall_progress.add_task("Total conversion", total=len(input_files))
    results: list[JobResult] = []
    batch = BatchOutputs(input_files)
    display = (
        Live(progress_group, console=console, refresh_per_second=4)
        if console.is_terminal
        else nullcontext()
    )
    try:
        with (
            display,
            ThreadPoolExecutor(max_workers=args.jobs) as executor,
        ):
            futures = [
                executor.submit(
                    worker_wrapper,
                    file_path,
                    args.output,
                    args.lut_file,
                    not args.no_lut,
                    encoder,
                    args.overwrite,
                    args.dry_run,
                    job_progress,
                    args.verbose,
                    overlays_supported,
                    args.sort_by_date,
                    args.suffix,
                    batch,
                )
                for file_path in input_files
            ]
            try:
                for completed_count, future in enumerate(
                    as_completed(futures), start=1
                ):
                    results.append(future.result())
                    overall_progress.update(overall_task, completed=completed_count)
            except KeyboardInterrupt:
                for future in futures:
                    future.cancel()
                raise
    except KeyboardInterrupt:
        console.print("[bold red]Interrupted by user. Exiting...[/bold red]")
        return 130

    failures = sum(not result.success for result in results)
    skipped = sum(result.skipped for result in results)
    succeeded = len(results) - failures - skipped
    completed_label = "planned" if args.dry_run else "converted"
    console.print(
        f"[bold green]Jobs finished:[/bold green] {succeeded} {completed_label}, "
        f"{skipped} skipped, {failures} failed."
    )
    return 1 if failures else 0


def main(argv: Sequence[str] | None = None) -> int:
    """Run the command line and return a shell-compatible exit status."""
    parser = build_parser()
    args = parser.parse_args(argv)
    logs_base = SCRIPT_DIR / "logs"
    if args.clear_all_logs and args.dry_run:
        parser.error("--clear-all-logs cannot be combined with --dry-run")

    root_logger = logging.getLogger()
    original_handlers = set(root_logger.handlers)
    original_level = root_logger.level
    try:
        if args.clear_all_logs:
            if logs_base.exists():
                shutil.rmtree(logs_base)
                console.print(f"Cleared {logs_base}", markup=False)
            return 0
        log_dir = args.log_dir or (
            logs_base / datetime.datetime.now().strftime("%Y%m%d_%H%M%S")
        )
        if args.dry_run and log_dir.resolve().is_relative_to(args.output.resolve()):
            parser.error("dry-run logs must be outside the output directory")
        log_file = setup_logging(log_dir, args.verbose)
        return _run_batch(args, logs_base, log_file)
    except OSError as error:
        console.print(f"ERROR: {error}", style="bold red", markup=False)
        return 1
    finally:
        for handler in set(root_logger.handlers) - original_handlers:
            root_logger.removeHandler(handler)
            handler.close()
        root_logger.setLevel(original_level)
