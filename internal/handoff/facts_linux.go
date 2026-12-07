//go:build linux

package handoff

import (
	"encoding/hex"
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	btrfsSuperMagic = 0x9123683E
	fsImmutableFL   = 0x00000010 // FS_IMMUTABLE_FL
)

// isImmutable reads the file's immutable attribute (FS_IOC_GETFLAGS).
func isImmutable(path string) (bool, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false, err
	}
	defer f.Close()
	flags, err := unix.IoctlGetUint32(int(f.Fd()), unix.FS_IOC_GETFLAGS)
	if err != nil {
		return false, err
	}
	return flags&fsImmutableFL != 0, nil
}

// isSubvolume: a btrfs subvolume's root directory has inode 256 (the way
// scripts/choir-state-gate reads it), on a btrfs file system.
func isSubvolume(path string) (bool, error) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return false, err
	}
	var fs unix.Statfs_t
	if err := unix.Statfs(path, &fs); err != nil {
		return false, err
	}
	return uint64(fs.Type) == btrfsSuperMagic && st.Ino == 256, nil
}

// btrfs_ioctl_get_subvol_info_args, 504 bytes (linux/btrfs.h): treeid u64, name[256], parent_id, dirid,
// generation, flags u64 each, uuid[16], parent_uuid[16], received_uuid[16], four transids, four timespecs of 16
// bytes, reserved[8] u64. BTRFS_IOC_GET_SUBVOL_INFO = _IOR(0x94, 60, 504). Not run on this build's host: the lead
// runs it on a real btrfs.
const (
	btrfsIocGetSubvolInfo = 0x81f8943c
	subvolInfoSize        = 504
	subvolFlagsOff        = 288
	subvolUUIDOff         = 296
	subvolReceivedOff     = 328
	btrfsSubvolRdonly     = 1 << 1
)

func subvolInfo(path string) (SubvolInfo, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return SubvolInfo{}, err
	}
	defer f.Close()
	var buf [subvolInfoSize]byte
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, f.Fd(), btrfsIocGetSubvolInfo, uintptr(unsafe.Pointer(&buf[0]))); e != 0 {
		return SubvolInfo{}, fmt.Errorf("BTRFS_IOC_GET_SUBVOL_INFO: %w", e)
	}
	flags := *(*uint64)(unsafe.Pointer(&buf[subvolFlagsOff]))
	zero := [16]byte{}
	var recv [16]byte
	copy(recv[:], buf[subvolReceivedOff:subvolReceivedOff+16])
	return SubvolInfo{
		UUID:     hex.EncodeToString(buf[subvolUUIDOff : subvolUUIDOff+16]),
		ReadOnly: flags&btrfsSubvolRdonly != 0,
		Received: recv != zero,
	}, nil
}
