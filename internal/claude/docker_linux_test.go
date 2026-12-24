package claude

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// Each product has its own images, which stay for its next agent. The rest is in internal/sandbox.
func TestDockerOfAProduct(t *testing.T) {
	programs := os.Getenv("OUTPOST_TEST_DOCKER")
	if programs == "" {
		leaveOut(t, "OUTPOST_TEST_DOCKER is no folder for the programs of Docker")
	}
	r := computer(t, true)
	own := filepath.Join(r.runner.Store.Docker(), "programs")
	if err := os.CopyFS(own, os.DirFS(programs)); err != nil {
		t.Fatal(err)
	}
	const image = "mirror.gcr.io/library/alpine:3.21"
	saved := func(product string) bool {
		all, _ := filepath.Glob(filepath.Join(r.runner.Store.Docker(), "images", product, "*", "fscheckpoint.pb"))
		return len(all) == 1
	}
	r.start()
	if got := r.run("docker pull -q " + image + "; docker run --rm " + image + " echo it runs"); !strings.Contains(got, "it runs") {
		t.Fatal(got)
	}
	r.eventually("the images are saved", func() bool { return saved("prod_shop") })
	r.stop()
	r.ends()

	r.job.Start = "start_2"
	r.start()
	if got := r.run("docker images -q | wc -l; p=pu; docker ${p}sh 127.0.0.1:1/x"); !strings.HasPrefix(got, "1\n") || !strings.Contains(got, "nobody was asked about this push") {
		t.Error("the next agent:", got)
	}
	r.stop()
	r.ends()

	r.job.Start, r.job.Product.ID, r.job.Settings.Permissions.Deploy = "start_3", "prod_other", protocol.Never
	r.start()
	if got := r.run("docker images -q | wc -l; docker push 127.0.0.1:1/x; ls /run/cloudready-outpost-docker/images"); !strings.HasPrefix(got, "0\n") || !strings.Contains(got, "isn't allowed on this computer") || strings.Contains(got, "prod_") {
		t.Error("an agent of another product:", got)
	}
	r.stop()
	r.ends()
	// The daemons and what they had on the disk went with the agents
	if left, _ := os.ReadDir(r.runner.Store.Agents()); len(left) > 0 {
		t.Error("left:", left)
	}
}
