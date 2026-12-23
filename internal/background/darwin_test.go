//go:build darwin

package background

import "os"

// installed says whether something starts Ground Control at the next login.
func installed() bool {
	file, err := agentFile()
	if err != nil {
		return false
	}
	_, err = os.Stat(file)
	return err == nil
}
