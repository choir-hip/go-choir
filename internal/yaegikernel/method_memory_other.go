//go:build !darwin

package yaegikernel

func methodMemoryAvailable() (uint64, error) { return readMemAvailable() }
