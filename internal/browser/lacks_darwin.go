package browser

import (
	"strings"

	"github.com/micah-williamson/cloudready-ground-control/internal/sandbox"
)

// Problems says what a window lacks on this computer.
func Problems([]string) []sandbox.Problem {
	if _, err := find("darwin", exists); err != nil {
		return []sandbox.Problem{{What: strings.ToUpper(err.Error()[:1]) + err.Error()[1:]}}
	}
	return nil
}
