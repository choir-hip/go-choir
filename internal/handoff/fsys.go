package handoff

import "os"

// FS is the file system the store writes through. It is an interface so that
// a test can cut a write at any step and tear any file at any byte, without
// sleeps: the fault-injecting implementation lives in the tests.
type FS interface {
	ReadFile(name string) ([]byte, error)
	// OpenTemp creates (or truncates) the named file for writing.
	OpenTemp(name string, perm os.FileMode) (WriteFile, error)
	Rename(oldpath, newpath string) error
	// SyncDir makes the directory's entries durable.
	SyncDir(dir string) error
	Remove(name string) error
}

// WriteFile is a file open for writing.
type WriteFile interface {
	Write(p []byte) (int, error)
	Sync() error
	Close() error
}
