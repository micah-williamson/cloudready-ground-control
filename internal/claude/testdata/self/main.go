// Stands in for Outpost in the tests: the part that runs in the sandboxes and holds an agent.
package main

import (
	"os"

	"github.com/oknormal/cloudready-outpost/internal/browser"
	"github.com/oknormal/cloudready-outpost/internal/docker"
	"github.com/oknormal/cloudready-outpost/internal/hold"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

func main() {
	sandbox.Hook()
	docker.Hook()
	browser.Hook()
	hold.Hook()
	os.Exit(2)
}
