package podcastworker

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"testing"
)

// The tests run decoders (fake ones) through the same hook the decode binaries
// install; the production package imports no os/exec.
func TestMain(m *testing.M) {
	ExecRun = func(ctx context.Context, bin string, args []string) ([]byte, []byte, error) {
		cmd := exec.CommandContext(ctx, bin, args...)
		var so, se bytes.Buffer
		cmd.Stdout, cmd.Stderr = &so, &se
		err := cmd.Run()
		return so.Bytes(), se.Bytes(), err
	}
	os.Exit(m.Run())
}
