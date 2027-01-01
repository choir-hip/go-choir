package yaegikernel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
)

var ErrMethodAdmission = errors.New("method admission refused")

type methodAdmissionKey struct{}

// WithMethodAdmission marks a spawn that can never wait for a busy
// ancestor. Both sandbox and process confinement carry the spawn context.
func WithMethodAdmission(ctx context.Context) context.Context {
	return context.WithValue(ctx, methodAdmissionKey{}, true)
}

func IsMethodAdmission(ctx context.Context) bool {
	return ctx != nil && ctx.Value(methodAdmissionKey{}) == true
}

func methodHeadroom(available uint64, root string) (uint64, error) {
	if root == "" {
		return available, nil
	}
	raw, err := os.ReadFile(filepath.Join(root, "memory.max"))
	if errors.Is(err, os.ErrNotExist) || strings.TrimSpace(string(raw)) == "max" {
		return available, nil
	}
	if err != nil {
		return 0, err
	}
	limit, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return 0, err
	}
	raw, err = os.ReadFile(filepath.Join(root, "memory.current"))
	if err != nil {
		return 0, err
	}
	current, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return 0, err
	}
	if current >= limit {
		return 0, nil
	}
	return min(available, limit-current), nil
}

var methodMemory struct {
	sync.Mutex
	reserved uint64
}

// ReserveMethodStack covers the measured mean host stack until the
// goroutine starts. A model call may complete without requesting a cell.
func ReserveMethodStack() (func(), error) {
	sample := []metrics.Sample{{Name: "/memory/classes/heap/stacks:bytes"}}
	metrics.Read(sample)
	claim := sample[0].Value.Uint64() / uint64(runtime.NumGoroutine())
	return reserveMethodMemory(claim, "")
}

// ReserveMethodWorker covers the interval between deciding to spawn a
// cell and handing it to the real worker ledger. Never count running RSS
// a second time against MemAvailable or memory.current.
func ReserveMethodWorker(role string) (func(), error) {
	desk, ok := deskmanifest.Lookup(role)
	if !ok || desk.Kind != deskmanifest.KindRole || desk.Parent != deskmanifest.GrantResearchSpawn || desk.Memory.WorkerMaxBytes == 0 {
		return nil, fmt.Errorf("%w: no sandbox budget for %q", ErrMethodAdmission, role)
	}
	root := ""
	if runtime.GOOS == "linux" {
		root = os.Getenv(DeskCgroupRootEnv)
	}
	return reserveMethodMemory(desk.Memory.WorkerMaxBytes, root)
}

func reserveMethodMemory(claim uint64, root string) (func(), error) {
	methodMemory.Lock()
	defer methodMemory.Unlock()
	available, err := methodMemoryAvailable()
	if err == nil {
		available, err = methodHeadroom(available, root)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMethodAdmission, err)
	}
	if claim == 0 || available < methodMemory.reserved+claim {
		return nil, fmt.Errorf("%w: %d bytes available, %d reserved, %d requested", ErrMethodAdmission, available, methodMemory.reserved, claim)
	}
	methodMemory.reserved += claim
	return func() { methodMemory.Lock(); methodMemory.reserved -= claim; methodMemory.Unlock() }, nil
}
