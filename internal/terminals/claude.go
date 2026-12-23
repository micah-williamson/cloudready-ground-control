package terminals

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// folds says that names in other letters are the same file, as they are on most disks of these systems.
const folds = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

func equal(a, b string) bool { return a == b || folds && strings.EqualFold(a, b) }

var version = regexp.MustCompile(`^\d+\.\d+\.\d+([-+][0-9A-Za-z.+-]+)?$`)

// isClaude says whether a program is the installed Claude Code, or another version of it. It updates itself, so one that runs is often older than the
// installed one. Each version has a file of its own then, and only the number in its path is different.
func isClaude(program, installed string) bool {
	if equal(program, installed) {
		return true
	}
	if filepath.Dir(program) == filepath.Dir(installed) && runtime.GOOS == "windows" &&
		strings.HasPrefix(strings.ToLower(filepath.Base(program)), strings.ToLower(filepath.Base(installed))+".old.") {
		return true // there it renames the file of the version that runs
	}
	return anotherVersion(program, installed) || strings.Contains(strings.ToLower(program), "claude") && sameFile(program, installed)
}

// anotherVersion says whether two paths are the same but for one version, such as …/versions/2.1.355 and …/versions/2.1.357.
func anotherVersion(one, other string) bool {
	a, b := strings.Split(filepath.ToSlash(one), "/"), strings.Split(filepath.ToSlash(other), "/")
	if len(a) != len(b) {
		return false
	}
	different := 0
	for i := range a {
		if equal(a[i], b[i]) {
			continue
		}
		if !version.MatchString(a[i]) || !version.MatchString(b[i]) {
			return false
		}
		different++
	}
	return different == 1
}

// sameFile is for one that has two names.
func sameFile(a, b string) bool {
	one, err := os.Stat(a)
	if err != nil {
		return false
	}
	other, err := os.Stat(b)
	return err == nil && os.SameFile(one, other)
}

func isNode(program string) bool {
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(program)), ".exe")
	return name == "node" || name == "nodejs"
}

// runsClaude says whether Node.js runs the script of Claude Code, as it does with older ones from npm.
func runsClaude(arguments []string, installed string) bool {
	for _, one := range arguments[min(1, len(arguments)):] {
		if strings.HasPrefix(one, "-") {
			continue
		}
		if !filepath.IsAbs(one) {
			return false
		}
		script, err := filepath.EvalSymlinks(one)
		return err == nil && (equal(script, installed) || strings.HasSuffix(filepath.ToSlash(script), "/@anthropic-ai/claude-code/cli.js"))
	}
	return false
}

var keyForm = regexp.MustCompile(`^[a-z0-9]{32,64}$`)

// keyIn finds the key that Claude Code connected to CloudReady with, in what the command from the page gives it:
//
//	--mcp-config '{"mcpServers":{"cloudready":{"type":"http","url":"https://cloudready.dev/mcp/<key>"}}}'
//
// The address of the server has to be the same to the letter. It gives nothing when there is no key or more than one.
func keyIn(arguments []string, server string) string {
	if server == "" {
		return ""
	}
	const option = "--mcp-config"
	found := ""
	for i := 1; i < len(arguments) && arguments[i] != "--"; i++ {
		var configs []string
		if one, ok := strings.CutPrefix(arguments[i], option+"="); ok {
			configs = []string{one}
		} else if arguments[i] == option {
			for i+1 < len(arguments) && !strings.HasPrefix(arguments[i+1], "-") { // it takes several
				i++
				configs = append(configs, arguments[i])
			}
		}
		for _, config := range configs {
			var is struct {
				Servers map[string]struct {
					URL string `json:"url"`
				} `json:"mcpServers"`
			}
			if json.Unmarshal([]byte(config), &is) != nil { // the name of a file
				continue
			}
			for _, one := range is.Servers {
				key, ok := strings.CutPrefix(one.URL, server+"/mcp/")
				if !ok || !keyForm.MatchString(key) || key == found {
					continue
				}
				if found != "" {
					return ""
				}
				found = key
			}
		}
	}
	return found
}
