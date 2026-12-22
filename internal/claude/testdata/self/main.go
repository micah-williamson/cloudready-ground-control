// Stands in for Ground Control in the tests: the part that runs in the sandbox and holds an agent.
package main

import (
	"os"

	"github.com/micah-williamson/cloudready-ground-control/internal/hold"
	"github.com/micah-williamson/cloudready-ground-control/internal/sandbox"
)

func main() {
	sandbox.Hook()
	hold.Hook()
	os.Exit(2)
}
