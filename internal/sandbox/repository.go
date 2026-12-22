package sandbox

import "path/filepath"

// Repository gives the folder with the repository of a folder, or "" without one. It only reads, and starts no git. An agent that starts here can't
// change its "config", but an earlier one can have made all of the repository.
func Repository(folder string) (string, error) {
	folder, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return "", err
	}
	return gitDir(folder)
}

// Remove deletes what an agent left in its folder, such as after a crash.
func Remove(dir string) error { return remove(dir) }
