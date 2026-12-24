package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/docker"
)

// withDocker gives an agent a Docker. OUTPOST_TEST_DOCKER is a folder that keeps its programs, which are downloaded once.
func withDocker(t *testing.T, c *Config, push docker.Push) {
	t.Helper()
	programs := os.Getenv("OUTPOST_TEST_DOCKER")
	if programs == "" {
		leaveOut(t, "OUTPOST_TEST_DOCKER is no folder for the programs of Docker")
	}
	c.Docker = &Docker{Programs: programs, Images: filepath.Join(os.Getenv("HOME"), ".cache/outpost/images"), Push: push, Fetch: &docker.Fetcher{Folder: programs, Log: t.Logf}}
	if err := os.MkdirAll(c.Docker.Images, 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestDockerBuildsAndRuns(t *testing.T) {
	_, c := computer(t)
	withDocker(t, &c, docker.AskedFirst)
	a := start(t, c)
	a.works("docker version")
	write(t, c.Folder+"/copy/Dockerfile", "FROM scratch\nCOPY f /f\n")
	write(t, c.Folder+"/copy/f", "hello")
	a.works("docker build -t copy copy")
	write(t, c.Folder+"/stages/Dockerfile", "FROM alpine:3.21 AS one\nRUN echo made > /one && adduser -D app\nFROM alpine:3.21\nRUN adduser -D app\nCOPY --from=one --chown=app /one /one\nUSER app\nRUN id -un > ~/me\nCMD [\"sh\", \"-c\", \"cat /one ~/me; stat -c %U /one ~/me\"]\n")
	a.works("docker build -q -t stages stages")
	if got := a.works("docker run --rm stages"); strings.Join(strings.Fields(got), " ") != "made app app app" {
		t.Error(got)
	}
}
