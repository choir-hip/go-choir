//go:build !windows

package podcastworker

import (
	"context"
	"fmt"
	"os"
	"syscall"
)

// MaxThreads is the most model threads the worker uses: the benchmark showed
// eight give nothing over four (docs/problems/podcast-clipping-work-was-never-written-down-2026-11-15.md).
const MaxThreads = 4

// BeAPoliteNeighbour lowers this process to the lowest CPU priority (nice 19)
// and, where `ionice` exists, the idle I/O class. ffmpeg and the model run as
// children and inherit both. These are manners on a host the worker shares,
// not limits on model calls. It returns what it could not do.
func BeAPoliteNeighbour() []error {
	var problems []error
	if err := syscall.Setpriority(syscall.PRIO_PROCESS, 0, 19); err != nil {
		problems = append(problems, fmt.Errorf("nice 19: %w", err))
	}
	// ionice is a decoder-side tool: a process that cannot run one (the feeds
	// process) leaves the I/O class to its unit (IOSchedulingClass=idle).
	if ExecRun != nil {
		if _, se, err := runDecoder(context.Background(), "ionice", "-c", "3", "-p", fmt.Sprint(os.Getpid())); err != nil {
			problems = append(problems, fmt.Errorf("ionice idle class: %v: %s", err, tail(se)))
		}
	}
	return problems
}
