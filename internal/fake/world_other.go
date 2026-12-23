//go:build !linux

package fake

// InWorld says whether this is the world of the tests, which there only is on Linux.
func InWorld() bool { return false }

// Live is only for that world.
func Live(run func() int) int { return run() }
