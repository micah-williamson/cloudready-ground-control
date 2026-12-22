//go:build !linux && !windows

package hold

import (
	"os/exec"
	"strconv"
	"strings"
)

// adopt isn't possible here: a program that cut itself loose from the agent before its end isn't found. NOT TRIED on a Mac.
func adopt() {}

func below(root int) []int {
	ps := exec.Command("/bin/ps", "-axo", "pid=,ppid=,stat=")
	out, _ := ps.Output()
	parents := map[int]int{}
	for line := range strings.Lines(string(out)) {
		f := strings.Fields(line)
		if len(f) < 3 || strings.HasPrefix(f[2], "Z") {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		if ps.Process != nil && pid == ps.Process.Pid {
			continue
		}
		parents[pid], _ = strconv.Atoi(f[1])
	}
	return tree(root, parents)
}
