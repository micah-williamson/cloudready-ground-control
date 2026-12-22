// Stands in for Ground Control in the tests: the part that runs inside, and a program that crashes with an agent running.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/micah-williamson/cloudready-ground-control/internal/sandbox"
)

func main() {
	sandbox.Hook()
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
