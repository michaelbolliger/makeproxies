// SPDX-License-Identifier: GPL-3.0-or-later
package main

import (
	"context"
	"fmt"
	"runtime"
	"sync"
)

// Zero means automatic. Hardware jobs and software encoders have separate
// limits so a batch of unsupported clips cannot start four full x265 pools.
func jobLimits(o options, cores int, apple, hardware bool) (jobs, cpu int) {
	jobs = o.jobs
	if jobs == 0 {
		jobs = 1
		if hardware && o.mode != "cpu" && cores >= 4 {
			jobs = 2
			if apple && cores >= 12 && o.noOverlays && o.size == "720p" {
				jobs = 4
			}
		}
	}
	cpu = min(jobs, max(1, cores/4))
	if o.mode != "cpu" || o.jobs == 0 {
		cpu = 1
	}
	return jobs, cpu
}

func (b *batch) process(ctx context.Context, files []string) []clipStatus {
	cores := runtime.GOMAXPROCS(0)
	hardware := false
	for _, family := range []string{"videotoolbox", "nvenc", "qsv", "amf"} {
		hardware = hardware || b.encoders[b.opts.codec+"_"+family]
	}
	jobs, cpu := jobLimits(b.opts, cores, runtime.GOOS == "darwin" && runtime.GOARCH == "arm64", hardware)
	jobs = min(jobs, len(files))
	b.cpuSlots = make(chan struct{}, min(jobs, cpu))
	b.showPercent = jobs == 1 && terminal(b.out.stream)
	b.opts.jobs = jobs
	b.opts.threads = min(16, max(1, cores/jobs))
	b.logger.Printf("Jobs: %d. CPU slots: %d. Threads per job: %d", jobs, cap(b.cpuSlots), b.opts.threads)

	// Probes finish out of order. Only the consumer reserves paths and
	// prints dry-run commands, always in source order.
	type prepared struct {
		job  conversion
		skip bool
		err  error
	}
	results := make([]clipStatus, len(files))
	slots := make(chan struct{}, jobs)
	window := min(len(files), min(4, max(2, jobs)))
	pending := make([]chan prepared, window)
	var workers sync.WaitGroup
	start := func(i int) {
		ch := make(chan prepared, 1)
		pending[i%window] = ch
		workers.Add(1)
		go func() {
			defer workers.Done()
			job, skip, err := b.prepare(ctx, i, files[i])
			ch <- prepared{job, skip, err}
		}()
	}
	for i := range window {
		start(i)
	}
	for index, file := range files {
		next := <-pending[index%window]
		if ctx.Err() != nil {
			break
		}
		if index+window < len(files) {
			start(index + window)
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		if b.events != nil {
			b.events <- jobEvent{index: index, status: reading}
			fmt.Fprintf(b.out, "[%d/%d] %s\n", index+1, len(files), file)
		}
		job, skip, err := next.job, next.skip, next.err
		if err == nil && !skip {
			job, skip, err = b.reserve(job)
		}
		if err != nil || skip || b.opts.dry {
			if err == nil && !skip {
				args := command(b.opts, job.media, job.candidates[0], job.audio, file, job.path)
				fmt.Fprintln(b.out, displayCommand(b.ffmpeg, args))
			}
			results[index] = b.finish(ctx, job, job.path, skip, err)
			<-slots
			continue
		}
		workers.Add(1)
		go func() {
			defer workers.Done()
			defer func() { <-slots }()
			path, skip, err := b.encode(ctx, job)
			results[index] = b.finish(ctx, job, path, skip, err)
		}()
	}
	workers.Wait()
	return results
}
