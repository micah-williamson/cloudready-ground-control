package journal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/micah-williamson/cloudready-ground-control/internal/protocol"
)

func TestJournal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	j := Open(path)
	j.most = 1000
	credential := protocol.NewCredential()
	j.Write("a name with\n2026-01-01 a line of its own, %s and /mcp/%s", credential, strings.Repeat("a1", 16))
	data, _ := os.ReadFile(path)
	if text := string(data); strings.Count(text, "\n") != 1 || strings.Contains(text, credential) || strings.Contains(text, "a1a1") ||
		strings.Count(text, "[key]") != 2 {
		t.Errorf("wrong: %s", text)
	}
	for range 200 {
		j.Write("%s", strings.Repeat("long ", 500))
	}
	all, _ := os.ReadDir(filepath.Dir(path))
	if len(all) != 2 {
		t.Errorf("%d files", len(all))
	}
	for _, one := range all {
		if info, _ := one.Info(); info.Size() > 2000 {
			t.Errorf("%s has %d bytes", one.Name(), info.Size())
		}
	}
}
