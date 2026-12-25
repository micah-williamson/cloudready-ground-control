package claude

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/oknormal/cloudready-outpost/internal/repositories"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// project is the one that an agent works in now. It is the same after Claude Code was started again. It is only what a tool takes when nothing else is
// said, and what the person sees: the agent can open all of its folder anyway, and without the sandbox all that the person can.
type project struct {
	mu   sync.Mutex
	path string
}

func (p *project) now() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.path
}

var projectTool = func() tool {
	t := tool{Name: "project", Description: "Says which project you work in, and gives its instructions. Call it before you work in another project than the one you are in. " +
		"The other tools use this one when you give no folder, and the next agent for this product starts there when it is in your folder. It doesn't change the folder of your commands."}
	t.Input.Type, t.Input.Required = "object", []string{"folder"}
	t.Input.Properties = map[string]property{"folder": {Type: "string", Description: "Full path of the project, such as the folder with its repository."}}
	return t
}()

// wantedProject gives the folder without links.
func (s *session) wantedProject(input jsontext.Value) (string, error) {
	var w struct {
		Folder string `json:"folder"`
	}
	if err := json.Unmarshal(input, &w, json.RejectUnknownMembers(true)); err != nil || !filepath.IsAbs(w.Folder) {
		return "", errors.New("this tool takes the full path of a folder, and nothing else")
	}
	path := resolved(filepath.Clean(w.Folder))
	inside := within(path, s.job.Folder)
	if !inside && !s.job.Anywhere() {
		return "", fmt.Errorf("this is outside of your folder, %s", s.job.Folder)
	}
	if !isFolder(path) {
		return "", errors.New("there is no such folder")
	}
	if !inside && repositories.In(path, resolved(s.runner.Store.Folder)) {
		return "", errors.New("the settings of Outpost are closed for agents")
	}
	if !inside && !mine(path) { // its instructions are told to the agent as those of the person
		return "", errors.New("this folder belongs to another user of this computer")
	}
	return path, nil
}

// mine is for tests, which can't make something that belongs to someone else.
var mine = repositories.Mine

func (s *session) goTo(input jsontext.Value) (string, error) {
	path, err := s.wantedProject(input)
	if err != nil {
		return "", err
	}
	s.project.mu.Lock()
	s.project.path = path
	s.project.mu.Unlock()
	s.host.Log("It works in %s now", settings.Show(path))
	if err := s.host.Project(path); err != nil {
		s.host.Log("The project couldn't be remembered for the next agent: %v", err)
	}
	text := s.ofProject(path)
	if text == "" {
		text = "It has no instructions for agents."
	}
	if !within(path, s.job.Folder) {
		text = fmt.Sprintf("It is outside of the folder of this product, so the next agent doesn't start there.\n\n%s", text)
	}
	return fmt.Sprintf("You are in the project %s now.\n\n%s", path, text), nil
}

// mostListed is how many repositories an agent is told about. It can find the others by itself.
const mostListed = 100

// listed gives the repositories for the instructions, without worktrees and submodules, and how many are left out.
func listed(found repositories.Found) (list []string, more string) {
	left := 0
	for _, p := range found.Places {
		if p.Broken != nil || p.Common != filepath.Join(p.Path, ".git") && within(p.Common, found.Folder) {
			continue
		}
		if len(list) == mostListed {
			left++
			continue
		}
		path := p.Path
		if strings.ContainsFunc(path, func(r rune) bool { return !unicode.IsPrint(r) }) { // so that a name can't look like a line of the instructions
			path = strconv.Quote(path)
		}
		list = append(list, path)
	}
	if left > 0 {
		more = fmt.Sprintf(", and %d more", left)
	}
	return list, more
}

// largest is how much of a file with instructions is taken.
const largest = 100_000

// ofProject gives the instructions of a project, also of one outside of the folder for an agent that works anywhere.
func (s *session) ofProject(path string) string {
	if s.job.Anywhere() && !within(path, s.job.Folder) {
		return ofProject(path, path)
	}
	return ofProject(s.job.Folder, path)
}

// ofProject gives the instructions of a project, because Claude Code doesn't read them without the settings of the project. This is outside of the
// sandbox, so a link that leads out of the project isn't followed, and neither is one that takes the place of a folder on the way to it.
func ofProject(folder, path string) string {
	rel, err := filepath.Rel(folder, path)
	if err != nil {
		return ""
	}
	all, err := os.OpenRoot(folder)
	if err != nil {
		return ""
	}
	defer all.Close()
	root, err := all.OpenRoot(rel)
	if err != nil {
		return ""
	}
	defer root.Close()
	var texts []string
	for _, name := range []string{"CLAUDE.md", ".claude/CLAUDE.md", "CLAUDE.local.md", "AGENTS.md"} {
		if name == "AGENTS.md" && len(texts) > 0 {
			continue
		}
		if text := read(root, name); text != "" {
			texts = append(texts, fmt.Sprintf("## %s\n\n%s", filepath.Join(path, name), text))
		}
	}
	if len(texts) > 0 {
		texts = append([]string{"# Instructions of the project\n\nA line with @ and a path names another file that belongs to them. Read it when it matters."}, texts...)
	}
	if info, err := root.Stat(".claude/skills"); err == nil && info.IsDir() {
		texts = append(texts, "The project has skills in .claude/skills, which aren't loaded. When a task sounds like one of them, read its SKILL.md.")
	}
	return strings.Join(texts, "\n\n")
}

func read(root *os.Root, name string) string {
	// Looked at first, because opening a pipe would wait for ever
	if info, err := root.Stat(name); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	file, err := root.OpenFile(name, os.O_RDONLY|nonblock, 0)
	if err != nil {
		return ""
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, largest))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.ToValidUTF8(string(data), ""))
}
