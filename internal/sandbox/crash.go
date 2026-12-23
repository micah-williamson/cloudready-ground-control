//go:build linux || windows

package sandbox

import "fmt"

// Git Bash can crash before it runs anything. In a sandbox, Windows sometimes puts the stack of a program where the runtime of Git Bash needs its
// heap (https://github.com/git-for-windows/msys2-runtime/pull/155, which isn't in Git for Windows 2.98.0-rc1). A program that was started again
// gets other addresses. Git Bash does the same for the programs that it starts itself.

const (
	accessViolation = 0xc0000005
	initFailed      = 0xc0000142
)

func isBash(shell string) bool { return shell == "bash" || shell == "sh" }

// neverStarted says that a shell crashed before it ran any of its command, so starting it again repeats nothing. Once its runtime works, Git Bash
// ends with other codes when it crashes, and also when a program crashes that it became. `started` is how many programs there were: the shell, the
// launcher in front of it, and the console of both. The command has started when there were more.
func neverStarted(shell string, code, started uint32) bool {
	return isBash(shell) && (code == accessViolation || code == initFailed) && started <= 3
}

// crashed is what the agent hears about a crash. The code alone says little: Claude Code only shows its lowest 8 bits, which are 5 for the most
// common crash.
func crashed(shell string, code uint32, unstarted bool) string {
	switch {
	case unstarted:
		return fmt.Sprintf("%s crashed as it started (%#x), and the command didn't run. This is a problem of Git for Windows. Try the command again", shell, code)
	case code>>28 == 0xc:
		return fmt.Sprintf("%s crashed (%#x). The command may have run in part", shell, code)
	}
	return ""
}

// plain is the code as shells on other systems give it. In those of Windows and of Git Bash, a crash can have lowest 8 bits of 0, which is all that
// some programs read.
func plain(shell string, code uint32) int {
	const signal = 128
	switch {
	case code < 256:
		return int(code)
	case code>>28 == 0xc:
		return signal + 11 // As after an access violation
	case isBash(shell) && code&0xff == 0 && code>>8 < 64: // Git Bash puts the signal that ended it there
		return signal + int(code>>8)
	case isBash(shell) && code&0xff == 0 && code>>8 < 256:
		return int(code >> 8)
	case code&0xff == 0:
		return 1
	}
	return int(code)
}
