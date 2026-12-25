package docker

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestLook(t *testing.T) {
	if !Supported() {
		t.Skip("there is no Docker for agents on this system")
	}
	t.Setenv("DOCKER_DEFAULT_PLATFORM", "")
	folder := t.TempDir()
	in := Inside{Folder: folder}
	for _, c := range []struct {
		args string
		want string // the program and its arguments, or a piece of why it doesn't work after a "!"
		push bool
	}{
		{"build -t x .", "docker-buildx build --network=host --build-arg=HTTP_PROXY=p -t x .", false},
		{"buildx build --push .", "docker-buildx build --network=host --build-arg=HTTP_PROXY=p --push .", true},
		{"image build -o type=registry .", "docker-buildx build --network=host --build-arg=HTTP_PROXY=p -o type=registry .", true},
		{"push x", "docker push x", true},
		{"--debug image push x", "docker --debug image push x", true},
		{"--config /c push x", "docker push x", true},
		{"manifest push x", "docker manifest push x", true},
		{"buildx imagetools create -t a b", "docker-buildx imagetools create -t a b", true},
		{"buildx imagetools inspect a", "docker-buildx imagetools inspect a", false},
		{"tag a b", "docker tag a b", false},
		{"image inspect a", "docker image inspect a", false},
		{"buildx ls", "docker-buildx ls", false},
		{"run --rm -it x sh -p", "docker run --env=HTTP_PROXY=p --rm -i -t --network=host x sh -p", false},
		{"run --network none x", "docker run --env=HTTP_PROXY=p --network=none x", false},
		{"run -v " + folder + "/a:/a x", "docker run --env=HTTP_PROXY=p -v " + folder + "/a:/a --network=host x", false},
		{"run -v cache:/a -v /a x", "docker run --env=HTTP_PROXY=p -v cache:/a -v /a --network=host x", false},
		{"run --mount type=volume,src=c,dst=/c x", "docker run --env=HTTP_PROXY=p --mount=type=volume,src=c,dst=/c --network=host x", false},
		{"container create --name=n x", "docker container create --env=HTTP_PROXY=p --name=n --network=host x", false},
		{"run -p 80:80 x", "!can't be published", false},
		{"run -dp 80:80 x", "!can't be published", false},
		{"run -P x", "!can't be published", false},
		{"run --publish-all=true x", "!can't be published", false},
		{"run --net=bridge x", "!network of your sandbox", false},
		{"run -v /home:/h x", "!can't be mounted", false},
		{"run -v/:/h x", "!can't be mounted", false},
		{"run -v ../../..:/h x", "!can't be mounted", false},
		{"run -v /var/run/docker.sock:/s x", "!can't be mounted", false},
		{"run --mount type=bind,source=/etc,target=/e x", "!can't be mounted", false},
		{"run --mount=target=/e,\"src=/etc\",type=bind x", "!can't be mounted", false},
		{"run --use-api-socket x", "!doesn't work", false},
		{"run --platform linux/s390x x", "!only run for linux/" + runtime.GOARCH, false},
		{"-H unix:///x ps", "!no other Docker", false},
		{"--context=x ps", "!no other Docker", false},
		{"compose up", "!Compose", false},
		{"network create x", "!no networks", false},
		{"buildx create", "!other builders", false},
		{"swarm init", "!doesn't work", false},
		{"plugin install x", "!doesn't work", false},
		{"unknown", "!doesn't work", false},
	} {
		p, err := look(strings.Fields(c.args), in, []string{"HTTP_PROXY=p"})
		if why, fails := strings.CutPrefix(c.want, "!"); fails {
			if err == nil || !strings.Contains(err.Error(), why) {
				t.Errorf("%s: %v %v", c.args, p.args, err)
			}
			continue
		}
		if got := p.program + " " + strings.Join(p.args, " "); err != nil || got != c.want || p.push != c.push {
			t.Errorf("%s: %s, push %v, %v", c.args, got, p.push, err)
		}
	}
	for args, is := range map[string]bool{"": true, "--version": true, "build --help": true, "buildx": true, "ps": false, "run x --help": false} {
		if p, err := look(strings.Fields(args), in, nil); err != nil || p.words != is {
			t.Errorf("%q: %v %v", args, p.words, err)
		}
	}
}

// Links lead somewhere else than their names say.
func TestMountsThroughLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no links")
	}
	outside := "/usr"
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Symlink(outside, folder+"/out")
	os.Symlink(folder+"/none", folder+"/broken")
	os.MkdirAll(folder+"/in", 0o755)
	os.Symlink(folder+"/in", folder+"/within")
	for path, open := range map[string]bool{"/in": true, "/within": true, "/new/one": true, "": true, "/out": false, "/out/bin": false, "/out/none": false, "/broken": false, "/../../../../../../etc": false} {
		if err := mountable(folder+path, folder); (err == nil) != open {
			t.Errorf("%q: %v", path, err)
		}
	}
}

func TestTheUserOfAMountedFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no user numbers")
	}
	folder, _ := filepath.EvalSymlinks(t.TempDir())
	me := strconv.Itoa(os.Getuid())
	for args, want := range map[string]string{"-u " + me + ":5 -v " + folder + ":/a": "0:0", "--user=" + me + " -v " + folder + ":/a": "0:0", "-u " + me: me, "-u 77 -v " + folder + ":/a": "77"} {
		all, _, err := split(strings.Fields(args))
		if err != nil {
			t.Fatal(err)
		}
		all, err = running(all, Inside{Folder: folder}, nil)
		if i := slices.IndexFunc(all, func(o option) bool { return o.name == "-u" || o.name == "--user" }); err != nil || i < 0 || all[i].value != want {
			t.Errorf("%s: %v %v", args, all, err)
		}
	}
}

func TestOtherPlatforms(t *testing.T) {
	if !Supported() {
		t.Skip("there is no Docker for agents on this system")
	}
	t.Setenv("DOCKER_DEFAULT_PLATFORM", "")
	folder := t.TempDir()
	os.WriteFile(folder+"/Dockerfile", []byte("FROM --platform=linux/s390x x\n"), 0o600)
	os.WriteFile(folder+"/usual", []byte("FROM --platform=$BUILDPLATFORM x\n"), 0o600)
	for args, is := range map[string]bool{"--platform linux/s390x .": true, "--platform=linux/" + runtime.GOARCH + " .": false, "--platform linux/" + runtime.GOARCH + ",linux/riscv64 .": true,
		folder: true, "-f " + folder + "/usual " + folder: false, "--file=" + folder + "/Dockerfile .": true} {
		if elsewhere(strings.Fields(args)) != is {
			t.Error(args)
		}
	}
	t.Setenv("DOCKER_DEFAULT_PLATFORM", "linux/s390x")
	if !elsewhere([]string{"."}) {
		t.Error("the variable doesn't count")
	}
}
