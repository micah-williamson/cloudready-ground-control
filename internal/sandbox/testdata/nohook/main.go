// A program that forgot sandbox.Hook. It notes each start in the file $STARTS.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/micah-williamson/cloudready-ground-control/internal/sandbox"
)

func main() {
	f, err := os.OpenFile(os.Getenv("STARTS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		panic(err)
	}
	f.WriteString("x")
	f.Close()
	sandbox.Problems(context.Background())
	program, _ := os.Executable()
	for _, helper := range []string{"", program} {
		if box, err := sandbox.New(sandbox.Config{Dir: os.Getenv("STARTS") + "-box", Folders: []string{os.Getenv("FOLDER")}, Helper: helper}); err == nil {
			box.Close()
			fmt.Println("it got a sandbox")
		}
	}
}
