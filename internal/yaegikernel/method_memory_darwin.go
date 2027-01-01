package yaegikernel

import "golang.org/x/sys/unix"

// Free pages plus reclaimable file-backed pages. hw.memsize includes
// wired and anonymous resident pages that a new worker cannot count on.
func methodMemoryAvailable() (uint64, error) {
	free, err := unix.SysctlUint32("vm.page_free_count")
	if err != nil {
		return 0, err
	}
	external, err := unix.SysctlUint32("vm.page_pageable_external_count")
	if err != nil {
		return 0, err
	}
	return (uint64(free) + uint64(external)) * uint64(unix.Getpagesize()), nil
}
