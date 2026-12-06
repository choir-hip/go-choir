package podcastworker

import (
	"context"
	"errors"
)

// ExecRun is the one way this package starts a decoder (ffmpeg, parakeet-cli,
// ionice). It is nil until a binary that is meant to run decoders installs it
// (internal/podcastexec.Install: cmd/podcast-decode and cmd/podcast-worker).
// cmd/podcast-feeds, the process that holds the operator API key, never does,
// and neither this package nor anything it imports reaches os/exec, so that
// binary cannot start a decoder: TestFeedsBinaryCannotExec proves it from the
// import graph. Return values: the child's stdout and stderr and its error.
var ExecRun func(ctx context.Context, bin string, args []string) (stdout, stderr []byte, err error)

// ErrNoDecoder is what a process without the hook gets when it asks for one.
var ErrNoDecoder = errors.New("this process cannot run a decoder")

func runDecoder(ctx context.Context, bin string, args ...string) (stdout, stderr []byte, err error) {
	if ExecRun == nil {
		return nil, nil, ErrNoDecoder
	}
	return ExecRun(ctx, bin, args)
}
