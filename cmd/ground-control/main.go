// Ground Control starts agents on this computer for chats in CloudReady. PROTOCOL.md has all that CloudReady can ask of it.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/oknormal/cloudready-ground-control/internal/app"
	"github.com/oknormal/cloudready-ground-control/internal/background"
	"github.com/oknormal/cloudready-ground-control/internal/browser"
	"github.com/oknormal/cloudready-ground-control/internal/claude"
	"github.com/oknormal/cloudready-ground-control/internal/control"
	"github.com/oknormal/cloudready-ground-control/internal/desktop"
	"github.com/oknormal/cloudready-ground-control/internal/hold"
	"github.com/oknormal/cloudready-ground-control/internal/link"
	"github.com/oknormal/cloudready-ground-control/internal/newest"
	"github.com/oknormal/cloudready-ground-control/internal/private"
	"github.com/oknormal/cloudready-ground-control/internal/repositories"
	"github.com/oknormal/cloudready-ground-control/internal/sandbox"
	"github.com/oknormal/cloudready-ground-control/internal/settings"
	"github.com/oknormal/cloudready-ground-control/internal/terminals"
)

// version is set by the build of a release.
var version = "0.1.0-dev"

func main() {
	// These have to be first: this program is also what runs in the sandbox of an agent and of a window, and what holds an agent.
	sandbox.Hook()
	browser.Hook()
	hold.Hook()
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "ground-control:", err)
		os.Exit(1)
	}
}

func run() error {
	store, err := settings.Place()
	if err != nil {
		return err
	}
	folder, err := os.Getwd()
	if err != nil {
		return err
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	return app.App{
		Version: version, Out: os.Stdout, Store: store, Folder: folder, Program: program, Administrator: private.Administrator(),
		Desktop: desktop.Desktop{}, Icon: desktop.Desktop{}, Open: desktop.Desktop{}.Open, Runner: &claude.Runner{Store: store, Screen: desktop.Screen}, Service: background.AtLogin{}, Times: link.Usual, Problems: sandbox.Problems,
		PageProblems: func() []sandbox.Problem { return browser.Problems(desktop.Screen()) },
		Repositories: repositories.Paths,
		Terminals: func(server string) control.Terminals {
			return &terminals.Finder{Server: server, Program: claude.Installed, States: claude.States}
		},
		Newest: func(ctx context.Context) (string, error) { return newest.Release(ctx, newest.Releases) },
	}.Do(context.Background(), os.Args[1:])
}
