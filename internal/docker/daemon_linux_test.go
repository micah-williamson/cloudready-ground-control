package docker

import (
	"os"
	"path/filepath"
	"testing"
)

func TestContainersOfTheAgentBefore(t *testing.T) {
	at := t.TempDir()
	for name, text := range map[string]string{"always": `{"Memory":9007199254740993,"RestartPolicy":{"Name":"always"}}`, "lower": `{"restartpolicy":{"Name":"always"}}`, "broken": `{`} {
		os.Mkdir(filepath.Join(at, name), 0o700)
		os.WriteFile(filepath.Join(at, name, "hostconfig.json"), []byte(text), 0o600)
	}
	if err := begin(at, []string{"/none"}); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"always": `{"Memory":9007199254740993}`, "lower": "{}"} {
		if got, _ := os.ReadFile(filepath.Join(at, name, "hostconfig.json")); string(got) != want {
			t.Errorf("%s: %s", name, got)
		}
	}
	if _, err := os.Stat(filepath.Join(at, "broken")); err == nil {
		t.Error("the broken one is still there")
	}
}
