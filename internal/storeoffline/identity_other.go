//go:build !unix

package storeoffline

import "os"

func sysIdentity(fi os.FileInfo) (dev, ino uint64) { return 0, 0 }
