//go:build !windows

package sandbox

import "runtime"

// Supported says whether this system has a sandbox. It can still lack something: see Problems.
func Supported() bool { return runtime.GOOS == "linux" || runtime.GOOS == "darwin" }
