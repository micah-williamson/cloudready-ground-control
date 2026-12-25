// Stands in for Outpost in the tests: the part that runs inside, and a program that crashes with an agent running.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/docker"
	"github.com/oknormal/cloudready-outpost/internal/hold"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

func main() {
	sandbox.Hook()
	docker.Hook()
	hold.Hook()
	if len(os.Args) == 2 && os.Args[1] == "agent" {
		agent()
		return
	}
	if os.Args[1] == "problems" { // Prints the commands that Problems suggests
		for _, p := range sandbox.Problems(context.Background()) {
			fmt.Fprintln(os.Stderr, p.What)
			fmt.Println(p.Fix)
		}
		return
	}
	var c sandbox.Config
	if err := json.NewDecoder(os.Stdin).Decode(&c); err != nil {
		panic(err)
	}
	box, err := sandbox.New(c)
	if err != nil {
		panic(err)
	}
	cmd := box.Agent(box.Prefix(), "sleep "+os.Args[1]+" & sleep "+os.Args[1])
	if err := box.Start(cmd); err != nil {
		panic(err)
	}
	fmt.Println("started")
	cmd.Wait()
}

// agent runs what it is told on its input, one after the other. It is the agent in the tests on Windows.
func agent() {
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var argv []string
		if in.Decode(&argv) != nil {
			return
		}
		ctx, stop := context.WithTimeout(context.Background(), time.Minute)
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.WaitDelay = time.Second
		text, err := []byte(nil), error(nil)
		switch argv[0] {
		case "read":
			text, err = os.ReadFile(argv[1])
		case "write":
			err = os.WriteFile(argv[1], []byte("x"), 0o600)
		case "file": // With a file for its output, as Claude Code does
			out, e := os.CreateTemp("", "output-")
			if err = e; err == nil {
				cmd = exec.Command(argv[1], argv[2:]...)
				cmd.Stdout, cmd.Stderr = out, out
				err = cmd.Run()
				out.Close()
				text, _ = os.ReadFile(out.Name())
			}
		case "kill": // Starts something, and ends it after a moment as Node.js does
			cmd = exec.Command(argv[1], argv[2:]...)
			if err = cmd.Start(); err == nil {
				time.Sleep(2 * time.Second)
				text, err = exec.Command("taskkill", "/pid", strconv.Itoa(cmd.Process.Pid), "/T", "/F").CombinedOutput()
				cmd.Wait()
			}
		default:
			text, err = cmd.CombinedOutput()
		}
		stop()
		answer := []string{string(text), ""}
		if err != nil {
			answer[1] = err.Error()
		}
		out.Encode(answer)
	}
}
