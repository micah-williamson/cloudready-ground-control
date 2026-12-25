// Stands in for Claude Code in the tests. It speaks the same lines, and does what the test writes into the folder "do" of its folder. What comes of
// it is in the file with the same name in "done".
package main

import (
	"bufio"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type step struct {
	Request jsontext.Value `json:"request,omitzero"` // asks Outpost, and waits for the answer
	Cancel  string         `json:"cancel,omitzero"`  // takes the request of that step back
	Line    jsontext.Value `json:"line,omitzero"`    // says this
	Run     string         `json:"run,omitzero"`     // a command, as Claude Code starts it
	Own     string         `json:"own,omitzero"`     // reads a file by itself
	Reach   string         `json:"reach,omitzero"`   // opens a website by itself
	Exit    *int           `json:"exit,omitzero"`
	Deaf    bool           `json:"deaf,omitzero"` // reads no more than one line from now on
}

var (
	mu      sync.Mutex
	waiting = map[string]chan jsontext.Value{}
	deaf    atomic.Bool
)

func say(what any) {
	data, _ := json.Marshal(what)
	mu.Lock()
	defer mu.Unlock()
	os.Stdout.Write(append(data, '\n'))
}

func note(name string, what any) {
	data, _ := json.Marshal(what)
	mu.Lock()
	defer mu.Unlock()
	f, _ := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	f.Write(append(data, '\n'))
	f.Close()
}

func done(name, text string) {
	os.WriteFile("done/."+name, []byte(text), 0o600)
	os.Rename("done/."+name, "done/"+name)
}

func main() {
	home, _ := os.UserHomeDir()
	login := filepath.Join(home, ".claude/.credentials.json")
	_, out := os.Stat(login)
	args := os.Args[1:]
	switch {
	case slices.Equal(args, []string{"--version"}):
		if data, err := os.ReadFile(filepath.Join(home, ".claude/version")); err == nil {
			fmt.Println(string(data))
			return
		}
		fmt.Println("2.1.356 (Claude Code)")
		return
	case slices.Equal(args, []string{"auth", "status"}):
		if _, err := os.Stat(filepath.Join(home, ".claude/silent")); err == nil {
			return
		}
		fmt.Printf("{\"loggedIn\": %v}\n", out == nil)
		if out != nil {
			os.Exit(1)
		}
		return
	case slices.Equal(args, []string{"agents", "--json"}): // what the sessions in terminals do, as the test has written it down
		data, err := os.ReadFile(filepath.Join(home, ".claude/agents.json"))
		if err != nil {
			data = []byte("[]")
		}
		os.Stdout.Write(data)
		return
	}
	signal.Ignore(syscall.SIGTERM) // the worst one
	files, session := map[string]string{}, "session-1"
	for i, a := range args {
		if i > 0 && args[i-1] == "--resume" {
			session = a
		}
		if i > 0 && slices.Contains([]string{"--settings", "--mcp-config", "--append-system-prompt-file"}, args[i-1]) {
			data, _ := os.ReadFile(a)
			files[args[i-1]] = string(data)
		}
	}
	cwd, _ := os.Getwd()
	os.Mkdir("do", 0o700)
	os.Mkdir("done", 0o700)
	note("started", map[string]any{"args": args, "env": os.Environ(), "files": files, "cwd": cwd})
	if _, err := os.Stat(filepath.Join(home, ".claude/forgot", session)); err == nil {
		fmt.Fprintln(os.Stderr, "No conversation found with session ID: "+session)
		os.Exit(1)
	}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<24)
	begun := false
	go steps()
	for in.Scan() {
		for deaf.Load() {
			time.Sleep(time.Hour)
		}
		var m struct {
			Type      string `json:"type"`
			Priority  string `json:"priority"`
			RequestID string `json:"request_id"`
			Request   struct {
				Subtype string `json:"subtype"`
			} `json:"request"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			Response struct {
				RequestID string `json:"request_id"`
			} `json:"response"`
		}
		if err := json.Unmarshal(in.Bytes(), &m); err != nil {
			note("heard", "BROKEN "+in.Text())
			continue
		}
		switch m.Type {
		case "user":
			note("heard", m.Message.Content)
			if m.Priority != "" {
				note("now", jsontext.Value(strings.Clone(in.Text())))
			}
			if !begun {
				begun = true
				if out != nil {
					say(map[string]any{"type": "assistant", "error": "authentication_failed", "message": map[string]any{"content": []any{}}})
					os.Exit(1)
				}
				say(map[string]any{"type": "system", "subtype": "init", "session_id": session})
			}
		case "control_request":
			note("heard", jsontext.Value(strings.Clone(in.Text())))
			say(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": m.RequestID, "response": map[string]any{}}})
		case "control_response":
			mu.Lock()
			if c := waiting[m.Response.RequestID]; c != nil {
				c <- jsontext.Value(strings.Clone(in.Text()))
			}
			mu.Unlock()
		}
	}
	select {} // Claude Code goes on when nobody is there any more
}

func steps() {
	seen := map[string]bool{}
	for ; ; time.Sleep(5 * time.Millisecond) {
		entries, _ := os.ReadDir("do")
		for _, e := range entries {
			name := e.Name()
			if seen[name] || strings.HasPrefix(name, ".") {
				continue
			}
			data, err := os.ReadFile("do/" + name)
			if err != nil {
				continue // Windows can refuse it for a moment after it got its name
			}
			seen[name] = true
			os.Remove("do/" + name)
			var s step
			if err := json.Unmarshal(data, &s); err != nil {
				done(name, err.Error())
				continue
			}
			go do(name, s)
		}
	}
}

func do(name string, s step) {
	switch {
	case s.Request != nil:
		c := make(chan jsontext.Value, 1)
		mu.Lock()
		waiting[name] = c
		mu.Unlock()
		say(map[string]any{"type": "control_request", "request_id": name, "request": s.Request})
		done(name, string(<-c))
	case s.Cancel != "":
		say(map[string]any{"type": "control_cancel_request", "request_id": s.Cancel})
		done(name, "")
	case s.Line != nil:
		say(s.Line)
		done(name, "")
	case s.Run != "":
		argv := []string{"bash", "-c", s.Run}
		if p := os.Getenv("CLAUDE_CODE_SHELL_PREFIX"); p != "" {
			argv = []string{p, s.Run}
		}
		cmd := exec.Command(argv[0], argv[1:]...)
		apart(cmd) // as Claude Code does
		out, err := cmd.CombinedOutput()
		text := string(out)
		if err != nil {
			text += "\nFAILED " + err.Error()
		}
		done(name, text)
	case s.Own != "":
		data, err := os.ReadFile(s.Own)
		if err != nil {
			data = []byte("FAILED " + err.Error())
		}
		done(name, string(data))
	case s.Reach != "":
		// Go leaves the proxy out for this computer, and Claude Code doesn't
		transport := &http.Transport{}
		if through, err := url.Parse(os.Getenv("HTTP_PROXY")); err == nil && through.Host != "" {
			transport.Proxy = http.ProxyURL(through)
		}
		r, err := (&http.Client{Transport: transport}).Get(s.Reach)
		if err != nil {
			done(name, "FAILED "+err.Error())
			return
		}
		data, _ := io.ReadAll(r.Body)
		done(name, r.Status+" "+string(data))
	case s.Deaf:
		deaf.Store(true)
		done(name, "")
	case s.Exit != nil:
		fmt.Fprintln(os.Stderr, "something broke")
		os.Exit(*s.Exit)
	}
}
