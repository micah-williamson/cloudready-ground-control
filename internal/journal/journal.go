// Package journal is the log on this computer: what CloudReady asked for, and what was started. Nothing of it is ever sent.
package journal

import (
	"fmt"
	"os"
	"regexp"
	"sync"
	"time"

	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
)

// It has at most two files of this size, the one that is written and the one before.
const most = 1 << 20

const longest = 600

// Keys never belong in here. This is only for a mistake, such as an error of another program that has one in it.
var secrets = regexp.MustCompile(`gc_[A-Za-z0-9_-]{43}|\b[a-z0-9]{32,64}\b`)

type Journal struct {
	path string
	most int64
	mu   sync.Mutex
}

func Open(path string) *Journal { return &Journal{path: path, most: most} }

// Before is the name of the older file.
func Before(path string) string { return path + ".1" }

// Write adds one line. When it can't be written, the program goes on without it.
func (j *Journal) Write(format string, values ...any) {
	line := protocol.Line(secrets.ReplaceAllString(fmt.Sprintf(format, values...), "[key]"), longest)
	j.mu.Lock()
	defer j.mu.Unlock()
	if info, err := os.Stat(j.path); err == nil && info.Size() > j.most {
		os.Rename(j.path, Before(j.path))
	}
	file, err := os.OpenFile(j.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	fmt.Fprintf(file, "%s  %s\n", time.Now().Format("2006-01-02 15:04:05"), line)
}
