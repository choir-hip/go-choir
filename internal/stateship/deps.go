package stateship

import (
	"context"
	"io"
	"time"
)

// SubvolInfo is what the program needs to know of a subvolume.
type SubvolInfo struct {
	UUID         string // this subvolume's own identifier
	ReceivedUUID string // on a received subvolume: the sender's UUID; "" otherwise
	ReadOnly     bool
}

// Btrfs is every btrfs operation the program makes.
type Btrfs interface {
	SnapshotRO(ctx context.Context, src, dst string) error
	SnapshotRW(ctx context.Context, src, dst string) error
	Delete(ctx context.Context, path string) error
	// Send writes `btrfs send --compressed-data [-p parent]` of snap to w.
	// parent is "" for a full send. It returns when the process has exited.
	Send(ctx context.Context, snap, parent string, w io.Writer) error
	// Receive runs `btrfs receive dir` on r.
	Receive(ctx context.Context, dir string, r io.Reader) error
	Info(ctx context.Context, path string) (SubvolInfo, error)
	// NestedSubvolumes lists subvolumes below path (not path itself).
	NestedSubvolumes(ctx context.Context, path string) ([]string, error)
	QuotaEnabled(ctx context.Context, path string) (bool, error)
}

// System is the operating system's part: space, mounts, attributes, jobs.
type System interface {
	FreeBytes(path string) (uint64, error)
	// MountOptions of the filesystem holding path (what mountinfo says).
	MountOptions(path string) ([]string, error)
	// MountsUnder lists mount points strictly below path.
	MountsUnder(path string) ([]string, error)
	// NoCOW lists paths under root that have copy-on-write turned off.
	NoCOW(root string) ([]string, error)
	// MaintenanceJobs lists scheduled defragment or balance jobs.
	MaintenanceJobs() ([]string, error)
	// EscapingSymlinks lists symlinks under root whose target resolves
	// outside root (PostgreSQL reaches pg_wal and tablespaces through them;
	// a snapshot copies the link and not what it points at).
	// alias is another path of the same tree (the live state, when root is its
	// snapshot): an absolute link into it is inside. allowStore names (relative to root) the links that may point into
	// /nix/store: host configuration, not state.
	EscapingSymlinks(root, alias string, allowStore []string) ([]string, error)
}

// Remote is the source, as the replica reaches it: three ssh commands, each
// with its own key.
type Remote interface {
	// Send starts the remote send and returns its stream. Close waits for the
	// remote process and returns its failure, if any.
	Send(ctx context.Context, parent string) (io.ReadCloser, error)
	Confirm(ctx context.Context, id string) error
	Manifest(ctx context.Context) ([]byte, error)
}

// PGInstance is a PostgreSQL started on a copy, in a network namespace with
// no route out.
type PGInstance interface {
	// WaitReady returns when the server accepts connections, that is, after
	// crash recovery has finished, or an error.
	WaitReady(ctx context.Context) error
	// Query runs sql in database db and returns the rows, one string per row,
	// fields separated by '|'.
	Query(ctx context.Context, db, sql string) ([]string, error)
	// Structure runs the structure check of every database; the context's
	// deadline is its time box.
	Structure(ctx context.Context) (string, error)
	Stop(ctx context.Context) error
}

// Postgres starts instances.
type Postgres interface {
	Start(ctx context.Context, dataDir string, port int) (PGInstance, error)
	// Sweep kills every process in the rehearsal's network namespace and
	// removes the namespace and the run directory: what a rehearsal that was
	// killed leaves behind. Called at the start of every rehearsal.
	Sweep(ctx context.Context) error
}

// SQLiteChecker runs `PRAGMA integrity_check` on a file.
type SQLiteChecker interface {
	Integrity(ctx context.Context, path string) (string, error)
}

// Deps is everything the program reaches outside itself.
type Deps struct {
	Btrfs  Btrfs
	Sys    System
	Remote Remote
	PG     Postgres
	SQLite SQLiteChecker
	Now    func() time.Time
	Rand   io.Reader
	// the replica's modes (command-line flags): the final pass of a planned
	// switch, and an operator's leave for a full send
	Final, Full bool
}

func (d *Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}
