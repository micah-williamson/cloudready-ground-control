//go:build !linux

package docker

// Hook is only needed on Linux.
func Hook() {}
