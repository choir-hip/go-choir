//go:build !linux

package handoff

import "fmt"

// Off Linux the immutable flag and btrfs subvolumes cannot be read, so every
// reading that needs them is an error, and an error refuses. The repairs can
// only be accepted on the host.
func isImmutable(path string) (bool, error) {
	return false, fmt.Errorf("the immutable flag cannot be read on this platform")
}

func isSubvolume(path string) (bool, error) {
	return false, fmt.Errorf("btrfs subvolumes cannot be read on this platform")
}

func subvolInfo(path string) (SubvolInfo, error) {
	return SubvolInfo{}, fmt.Errorf("btrfs subvolume identity cannot be read on this platform")
}
