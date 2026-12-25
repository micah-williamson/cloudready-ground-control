//go:build !linux && !windows

package hold

import (
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// adopt isn't possible here, so the system takes a program away from the agent once the one that started it has ended. Its group still says where it
// comes from. Only one that also left the group before the end of the agent, and lost the program that started it, isn't found.
func adopt() {}

// belowOf gives what finds all that the agent started. It remembers the groups that it saw, for what is started and left alone while it looks.
func belowOf(agent int) func(root int) []int {
	groups := map[int]bool{agent: true}
	return func(root int) []int { return below(root, groups) }
}

func below(root int, groups map[int]bool) (all []int) {
	ps := exec.Command("/bin/ps", "-axo", "pid=,ppid=,pgid=,stat=")
	out, _ := ps.Output()
	parents, group := map[int]int{}, map[int]int{}
	for line := range strings.Lines(string(out)) {
		f := strings.Fields(line)
		if len(f) < 4 || strings.HasPrefix(f[3], "Z") {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		if ps.Process != nil && pid == ps.Process.Pid {
			continue
		}
		parents[pid], _ = strconv.Atoi(f[1])
		group[pid], _ = strconv.Atoi(f[2])
	}
	all = tree(root, parents)
	for _, pid := range all {
		groups[group[pid]] = true
	}
	delete(groups, group[root]) // its own
	for pid := range parents {
		if groups[group[pid]] && !slices.Contains(all, pid) {
			all = append(all, pid)
		}
	}
	return all
}
