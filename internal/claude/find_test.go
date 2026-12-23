package claude

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBehindTheScriptOfNpm(t *testing.T) {
	npm := t.TempDir()
	script, real := filepath.Join(npm, "claude.CMD"), filepath.Join(npm, "node_modules", "@anthropic-ai", "claude-code", "bin", "claude.exe")
	if got := behindScript(script); got != script {
		t.Error("with nothing behind it:", got)
	}
	if err := os.MkdirAll(filepath.Dir(real), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := behindScript(script); got != real {
		t.Error(got)
	}
	if other := filepath.Join(npm, "claude.exe"); behindScript(other) != other {
		t.Error("a program is taken as it is")
	}
}
