package hold

import (
	"bytes"
	"os"
	"strconv"
	"syscall"
)

// adopt makes this program the parent of what the agent starts and leaves alone, so that it is found again.
func adopt() {
	const setChildSubreaper = 36
	syscall.RawSyscall(syscall.SYS_PRCTL, setChildSubreaper, 1, 0)
}

// belowOf gives what finds all that the agent started. adopt is enough for that here.
func belowOf(int) func(root int) []int { return below }

func below(root int) []int {
	entries, _ := os.ReadDir("/proc")
	parents := map[int]int{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		data, _ := os.ReadFile("/proc/" + e.Name() + "/stat")
		// "12 (name) S 7 …", and a name can have anything in it
		fields := bytes.Fields(data[bytes.LastIndexByte(data, ')')+1:])
		if len(fields) > 1 && fields[0][0] != 'Z' {
			parents[pid], _ = strconv.Atoi(string(fields[1]))
		}
	}
	return tree(root, parents)
}
