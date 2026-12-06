// Package podcastexec installs the one place the podcast worker's decoders are
// started. It is imported by the processes that run decoders (cmd/podcast-decode,
// cmd/podcast-worker) and by no other: the feeds process, which holds the
// operator key, has no os/exec in its import graph.
package podcastexec

import (
	"bytes"
	"context"
	"os/exec"

	"github.com/yusefmosiah/go-choir/internal/podcastworker"
)

// Install sets podcastworker.ExecRun.
func Install() {
	podcastworker.ExecRun = func(ctx context.Context, bin string, args []string) ([]byte, []byte, error) {
		cmd := exec.CommandContext(ctx, bin, args...)
		var so, se bytes.Buffer
		cmd.Stdout, cmd.Stderr = &so, &se
		err := cmd.Run()
		return so.Bytes(), se.Bytes(), err
	}
}
