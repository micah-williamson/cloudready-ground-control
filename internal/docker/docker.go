// Package docker gives the agents a Docker of their own, inside of their sandbox. The one of the computer stays closed: whoever reaches its socket can
// open any file of the computer as root.
//
//	programs.go   fetches the programs once for the computer, with checksums that are written down here. Outside of the sandbox
//	images.go     the folder with the images of each product. Outside of the sandbox
//	command.go    the command `docker` of an agent: what it can do, and what it says about the rest
//	options.go    reads its options
//	daemon.go     starts the daemon with the first command, and saves the images
//	gate.go       is between the commands and the daemon, and keeps back a push that nobody was asked about
//
// The daemon is the one of Docker, unchanged. It needs root and many users, which the sandbox has neither of, so it runs in gVisor: a kernel in a
// program, which needs no rights at all. For the computer all of it is a program like any other that the agent starts, and it can do no more than those.
// Containers use the network of the sandbox, so the filter for websites counts for them too.
package docker

import "runtime"

// Where it is in the sandbox.
const (
	Place    = "/run/cloudready-outpost-docker"
	Folder   = Place + "/bin" // first in PATH
	Command  = Folder + "/docker"
	Programs = Place + "/programs"
	Images   = Place + "/images"
	Settings = Place + "/settings.json"
	Fetch    = Place + "/fetch" // the socket where Programs.Serve answers

	logins  = Place + "/logins"
	private = Place + "/private" // only the daemon sees what is in it
)

// The variables with which a command starts in the sandbox.
const (
	// Asked has a secret for commands that the permission to deploy was looked up for before they started.
	Asked = "OUTPOST_ASKED"
	// Began is the process of the whole command. A login for a registry ends with it.
	Began = "OUTPOST_COMMAND"
)

// Push says whether images can be pushed.
type Push string

const (
	Never Push = "never"
	// AskedFirst is only for a command with Asked
	AskedFirst Push = "asked"
	Always     Push = "always"
)

// Inside is what the command `docker` has to know. Commands can read it.
type Inside struct {
	Folder string // of the agent, which containers can mount
	Push   Push
	Secret string // the checksum of what is in Asked
	Keep   bool   // the images stay for the next agent
}

// Hub are the websites that Docker Hub needs. Which of the last two has an image depends on where the computer is.
var Hub = []string{"registry-1.docker.io", "auth.docker.io", "production.cloudfront.docker.com", "production.cloudflare.docker.com"}

// Megabytes is what the first use downloads.
func Megabytes() int64 { return usual().megabytes() }

// Supported says whether agents have it on this system. On others nothing of it was built yet: gVisor only runs on Linux.
func Supported() bool {
	return runtime.GOOS == "linux" && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64")
}
