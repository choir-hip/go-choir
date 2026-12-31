package store

import (
	"os"
	"path/filepath"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// The maintenance worker escalates at 512 MiB but cannot reset a pinned
// reader. Allow two such windows of growth, never past 4 GiB absolute
// (Paper has already reached 3.51 GiB), and preserve the compact disk floor.
// These are cancellation thresholds, not a hard quota on concurrent writers.
const worldStreamGrowth int64 = 1 << 30

func worldStreamGuard(path string, growth int64) func() func() error {
	return func() func() error {
		var mu sync.Mutex
		var low int64 = -1
		return func() error {
			mu.Lock()
			defer mu.Unlock()
			free, err := filesystemFreeBytes(filepath.Dir(path))
			if err != nil || free < 2<<30 {
				return objectgraph.ErrStreamWAL
			}
			info, err := os.Stat(path + "-wal")
			var size int64
			if err == nil {
				size = info.Size()
			} else if !os.IsNotExist(err) {
				return objectgraph.ErrStreamWAL
			}
			// Account for a checkpoint between admission and the first SQLite read.
			if low < 0 || size < low {
				low = size
			}
			if size >= 4<<30 || size-low >= growth {
				return objectgraph.ErrStreamWAL
			}
			return nil
		}
	}
}
