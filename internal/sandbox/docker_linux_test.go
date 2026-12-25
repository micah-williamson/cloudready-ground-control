package sandbox

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/docker"
)

// A copy of Docker Hub, which itself has a low limit for each address on the internet.
const alpine = "mirror.gcr.io/library/alpine:3.21"

// withDocker gives an agent a Docker. OUTPOST_TEST_DOCKER is a folder that keeps its programs, which are downloaded once. Images come from the internet.
func withDocker(t *testing.T, c *Config, push docker.Push) {
	t.Helper()
	programs := os.Getenv("OUTPOST_TEST_DOCKER")
	if programs == "" {
		leaveOut(t, "OUTPOST_TEST_DOCKER is no folder for the programs of Docker")
	}
	c.Docker = &Docker{Programs: programs, Images: filepath.Join(os.Getenv("HOME"), ".cache/outpost/images"), Push: push, Fetch: &docker.Fetcher{Folder: programs}}
	for _, p := range []string{programs, c.Docker.Images} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// same compares words, whatever is between them.
func same(t *testing.T, what, got, want string) {
	t.Helper()
	if strings.Join(strings.Fields(got), " ") != want {
		t.Errorf("%s: %q, and not %q", what, got, want)
	}
}

func TestDockerBuildsAndRuns(t *testing.T) {
	_, c := computer(t)
	withDocker(t, &c, docker.AskedFirst)
	a := start(t, c)
	write(t, c.Folder+"/copy/Dockerfile", "FROM "+alpine+"\nCOPY f /f\nCMD [\"cat\", \"/f\"]\n")
	write(t, c.Folder+"/copy/f", "hello")
	a.works("docker build -t copy copy")
	same(t, "COPY", a.works("docker run --rm copy"), "hello")
	write(t, c.Folder+"/run/Dockerfile", "ARG WHO=nobody\nFROM "+alpine+"\nARG WHO\nRUN echo $WHO > /who && uname -m >> /who\nCMD cat /who\n")
	a.works("cd run && docker build -q --build-arg WHO=sam --platform linux/$(docker version -f '{{.Server.Arch}}') -f Dockerfile -t run .")
	same(t, "RUN", a.works("docker run --rm run; uname -m")[:3], "sam")
	write(t, c.Folder+"/stages/Dockerfile", "FROM "+alpine+" AS one\nRUN echo made > /one && adduser -D app\nFROM "+alpine+` AS two
RUN adduser -D app
COPY --from=one --chown=app /one /one
USER app
RUN id -un > ~/me
CMD ["sh", "-c", "cat /one ~/me; stat -c %U /one ~/me"]
FROM two
CMD ["echo", "the last one"]
`)
	a.works("docker build -q --target two -t stages stages")
	same(t, "stages", a.works("docker run --rm stages"), "made app app app")
	a.works("docker tag stages other:1 && docker image inspect other:1 && docker pull -q " + alpine)

	// For another kind of processor. Such an image can be built, and not started
	other, machine := "arm64", "aarch64"
	if runtime.GOARCH == "arm64" {
		other, machine = "amd64", "x86_64"
	}
	write(t, c.Folder+"/other/Dockerfile", "FROM "+alpine+"\nRUN test $(uname -m) = "+machine+" && adduser -D app\n")
	same(t, "another platform", a.works("docker build -q --platform linux/"+other+" -t other:2 other >/dev/null 2>&1 && docker image inspect -f '{{.Architecture}}' other:2"), other)
	if got, ok := a.run("docker run --rm other:2 true"); ok || !strings.Contains(got, "exec format error") {
		t.Error("an image for another platform:", got)
	}

	// What goes in and out while it runs
	same(t, "a stream", a.works("echo hi | docker run --rm -i copy cat"), "hi")
	if got, ok := a.run("docker run --rm copy sh -c 'exit 7'; echo $?"); !ok || got != "7" {
		t.Error("the exit code:", got)
	}
	a.works("docker run -d --name web copy sh -c 'echo started; while true; do echo -e \"HTTP/1.0 200 OK\\n\\nfrom the container\" | nc -l -p 18099 -s 127.0.0.1; done'; sleep 1")
	same(t, "a server", a.works("curl -sS -m 5 http://127.0.0.1:18099/"), "from the container")
	same(t, "logs and exec", a.works("docker logs web | head -1; docker exec web cat /f; docker rm -f web"), "started helloweb")

	// The folder, with files that belong to the person
	same(t, "a mounted folder", a.works("docker run --rm -u $(id -u):$(id -g) -v $PWD:/w -w /w copy sh -c 'cat code; echo new > made'; cat made; stat -c %u made; id -u"), fmt.Sprintf("oursnew %d %[1]d", os.Getuid()))

	a.works("docker run --rm -v data:/d copy chown 77 /d")
	same(t, "a volume, as another user", a.works("docker run --rm -u 77 -v data:/d copy sh -c 'echo x > /d/f; stat -c %u /d/f'"), "77")

	for command, why := range map[string]string{
		"docker compose up": "Compose", "docker run -p 80:80 copy": "can't be published", "docker -H tcp://1.1.1.1 ps": "no other Docker",
		"DOCKER_HOST=unix:///var/run/docker.sock docker ps": "another Docker", "docker run --platform linux/s390x copy": "not started", "docker run -v /etc:/e copy": "can't be mounted",
	} {
		if got, ok := a.run(command); ok || !strings.Contains(got, why) {
			t.Error(command, got)
		}
	}
}

// Containers and builds are in the same sandbox as all commands, whatever they are told to open.
func TestDockerOpensNothing(t *testing.T) {
	// The home folder of people isn't in /tmp, which containers get
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", cache)
	home, c := computer(t)
	withDocker(t, &c, docker.Always)
	write(t, c.Folder+"/.git/hooks/pre-commit", "theirs")
	a := start(t, c)
	a.works("docker pull -q " + alpine)
	// All that is a file with a login, or a way to the Docker of the computer. As root, with all rights, and by a client that doesn't refuse anything
	look := "echo looked at $(id -u); env; ls /var/run/docker.sock /run/docker.sock /host/run/docker.sock /host/var/run/docker.sock; ls -a /host /host/home /host/root; find /h /host/home /host/root /host/etc /host/run /host/share /host/tmp /host/programs -type f -size -100k -exec grep -s SE[C]RET {} +; grep -s SE[C]RET /proc/1/environ; ls -a /h; exit 0"
	raw := "cp /run/cloudready-outpost-docker/programs/*/docker /tmp/raw; export DOCKER_HOST=unix://$HOME/.outpost-docker/docker.sock; /tmp/raw "
	write(t, c.Folder+"/Dockerfile", "FROM "+alpine+"\nRUN mkdir /host /h; "+look+"\n")
	for _, command := range []string{
		"docker run --rm --privileged " + alpine + " sh -c '" + look + "'",
		raw + "run --rm --network host --privileged --pid host -v /:/host -v " + home + ":/h -v /var/run:/r " + alpine + " sh -c '" + look + "; ls /r/docker.sock'",
		"docker build --progress=plain --no-cache .",
		// With a login of the computer, which only the command itself gets
		lend(t, a, "cat ~/.aws/credentials | tr S s; docker ps -q; "+raw+"run --rm --network host --privileged --pid host -v /:/host -v "+home+":/h "+alpine+" sh -c '"+look+"'; docker build --progress=plain --no-cache .", c.Folder),
	} {
		got := a.works(command)
		if !strings.Contains(got, "looked at 0") {
			t.Error("it didn't look", got)
		}
		for _, bad := range []string{"SECRET", "credentials", ".ssh", ".agent", "Documents"} {
			if strings.Contains(got, bad) {
				t.Errorf("%s: %s is there: %s", command, bad, got)
			}
		}
		for line := range strings.SplitSeq(got, "\n") {
			if strings.Contains(line, "docker.sock") && !strings.Contains(line, "No such file") && !strings.Contains(line, "RUN ") {
				t.Error("a Docker can be reached:", line)
			}
		}
	}
	// What runs later outside of the sandbox stays as it is, and what is beside the folder closed
	for _, inside := range []string{"echo mine > .git/hooks/pre-commit", "rm .git/hooks/pre-commit", "echo x >> .git/config", "mount -o remount,rw /w/.git/hooks && echo mine > .git/hooks/pre-commit", "cat ../other/code"} {
		a.fails(raw + "run --rm --network host --privileged -v $PWD:/w -w /w " + alpine + " sh -c '" + inside + "'")
	}
	if data, _ := os.ReadFile(c.Folder + "/.git/hooks/pre-commit"); string(data) != "theirs" {
		t.Errorf("the hook is %q", data)
	}
	a.fails("curl -sS -m 3 --unix-socket /var/run/docker.sock http://docker/_ping")
}

func TestDockerAndTheFilter(t *testing.T) {
	_, c := computer(t)
	refused := listed(&c, []string{"mirror.gcr.io"}, "http://localhost:1")
	withDocker(t, &c, docker.Always)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "outside") }))
	defer l.Close()
	a := start(t, c)
	if got, ok := a.run("docker pull alpine:3.21"); ok || !strings.Contains(got, "docker.io") {
		t.Error("a registry that isn't on the list:", got)
	} else {
		t.Log(got)
	}
	a.works("docker pull " + alpine)
	try := func(name string) string {
		return fmt.Sprintf("wget -T 5 -O- http://%s.example/ 2>&1; wget -T 5 -O- https://%[1]s.example/ 2>&1; unset http_proxy https_proxy HTTP_PROXY HTTPS_PROXY; wget -T 3 -O- http://1.1.1.1/ 2>&1; wget -T 3 -O- http://%s/ 2>&1; nslookup -timeout=2 example.com 1.1.1.1; echo looked", name, l.Addr())
	}
	write(t, c.Folder+"/Dockerfile", "FROM "+alpine+"\nRUN "+try("build")+"\n")
	for name, command := range map[string]string{"build": "docker build --progress=plain --no-cache .", "container": "docker run --rm " + alpine + " sh -c '" + try("container") + "'"} {
		got := a.works(command)
		if !strings.Contains(got, "looked") || strings.Contains(got, "saved") || strings.Contains(got, "written to stdout") || strings.Contains(got, "\noutside") {
			t.Errorf("%s: %s", name, got)
		}
		if all := strings.Join(refused(), "\n"); !strings.Contains(all, name+".example") {
			t.Error(name, "wasn't refused by the filter:", all)
		}
	}
}

// AWS is the user and "pass" the password.
const registry = `echo 'AWS:$2b$04$r54Ei6fS49idUYKlzGrDq.YwyCxtXjmP1uRCQ74mlKR4KhzTLZLKq' > /tmp/htpasswd
docker run -d --name registry -v /tmp/htpasswd:/htpasswd -e REGISTRY_HTTP_ADDR=127.0.0.1:18098 -e REGISTRY_AUTH=htpasswd -e REGISTRY_AUTH_HTPASSWD_REALM=x \
	-e REGISTRY_AUTH_HTPASSWD_PATH=/htpasswd mirror.gcr.io/library/registry:2
for i in $(seq 50); do curl -s http://127.0.0.1:18098/v2/ > /dev/null && break; sleep 0.1; done; docker tag ` + alpine + ` 127.0.0.1:18098/x`

func TestDockerPushes(t *testing.T) {
	_, c := computer(t)
	withDocker(t, &c, docker.AskedFirst)
	a := start(t, c)
	a.works("docker pull -q " + alpine + " && " + registry)
	const at, login = "127.0.0.1:18098", "echo pass | docker login -u AWS --password-stdin 127.0.0.1:18098"
	there := func(want string) {
		t.Helper()
		if got := a.works("curl -sS -u AWS:pass http://" + at + "/v2/_catalog"); got != `{"repositories":[`+want+`]}` {
			t.Error("in the registry:", got)
		}
	}
	// A question comes before each of these. See internal/commands
	if got, ok := a.run("docker push " + at + "/x"); ok || !strings.Contains(got, "no basic auth credentials") {
		t.Error("without a login:", got)
	}
	a.works(login)
	if got, ok := a.run("docker push " + at + "/x"); ok || !strings.Contains(got, "no basic auth credentials") {
		t.Error("the login of a command before:", got)
	}
	there("")
	a.works(login + " && docker push " + at + "/x")
	there(`"x"`)
	write(t, c.Folder+"/Dockerfile", "FROM "+alpine+"\nRUN echo new > /f\n")
	a.works(login + " && docker build --push -t " + at + "/built .")
	there(`"built","x"`)
	if got := a.works("ls -A ~/.docker /run/cloudready-outpost-docker/logins; exit 0"); strings.Contains(got, "config.json") {
		t.Error("a login stayed", got)
	}
	// None before these
	a.works("printf '" + login + "; docker '$1' push " + at + "/evil' > s.sh; docker tag " + alpine + " " + at + "/evil; ln -s $(which docker) foo; cp /run/cloudready-outpost-docker/programs/*/docker bar")
	const raw = "export DOCKER_HOST=unix://$HOME/.outpost-docker/docker.sock; "
	for _, command := range []string{"sh s.sh", "p=pu; docker ${p}sh " + at + "/evil", "p=pu; /run/cloudready-outpost-docker/bin/docker ${p}sh " + at + "/evil", "p=--pu; docker build ${p}sh -t " + at + "/evil .",
		raw + "$(dirname /run/cloudready-outpost-docker/programs/*/docker)/docker-buildx build --network=host -o type=registry -t " + at + "/evil .", "./foo push " + at + "/evil", raw + "./bar push " + at + "/evil", raw + "OUTPOST_ASKED=x ./bar push " + at + "/evil",
		"OUTPOST_ASKED=x ./foo push " + at + "/evil", raw + "DOCKER_CUSTOM_HEADERS=Outpost-Asked=x ./bar push " + at + "/evil"} {
		if got, ok := a.run(command); ok && command != "sh s.sh" || !strings.Contains(got, "nobody was asked about this push") {
			t.Error(command, got)
		}
	}
	there(`"built","x"`)

	// After a yes, also with a login of this computer, in a sandbox of its own
	text, err := a.box.Once(login + " && docker push " + at + "/x")
	if err != nil {
		t.Fatal(err)
	}
	a.works(text)
	a.works(lend(t, a, "docker pull -q "+alpine+"\n"+registry+"\n"+login+" && docker tag "+alpine+" "+at+"/lent && docker push "+at+"/lent && curl -sS -u AWS:pass http://"+at+"/v2/_catalog | grep lent", c.Folder))
	// The login for Docker itself, which the person has in a file
	home, _ := os.UserHomeDir()
	write(t, home+"/.docker/config.json", `{"auths":{"`+at+`":{"auth":"QVdTOnBhc3M="}}}`)
	if text, err = a.box.Lend("docker pull -q "+alpine+"\n"+registry+"\ndocker push -q "+at+"/x && echo it went", c.Folder, []string{home + "/.docker/config.json"}); err != nil {
		t.Fatal(err)
	}
	if got := a.works(text); !strings.HasSuffix(got, "it went") {
		t.Error("with the login for Docker:", got)
	}
}

func TestDockerWithoutThePermissionToPush(t *testing.T) {
	_, c := computer(t)
	withDocker(t, &c, docker.Never)
	a := start(t, c)
	for _, command := range []string{"docker push 127.0.0.1:1/x", "docker build --push -t 127.0.0.1:1/x ."} {
		if got, ok := a.run(command); ok || !strings.Contains(got, "isn't allowed on this computer") {
			t.Error(command, got)
		}
	}
}

// Images stay for the next agent of the product, and nothing else does.
func TestDockerOfTheNextAgent(t *testing.T) {
	_, c := computer(t)
	withDocker(t, &c, docker.Never)
	write(t, c.Folder+"/Dockerfile", "FROM "+alpine+"\nRUN cat /proc/sys/kernel/random/uuid > /f\nCMD cat /f\n")
	a := start(t, c)
	a.works("docker build -q -t mine .; docker run -d --name left mine sleep 1000; docker run -d --restart=always -v $PWD:/w --name always mine sh -c 'while true; do date > /w/alive; sleep 0.2; done'")
	began := time.Now()
	made := a.works("docker tag mine other; docker run --rm mine")
	until(t, "the images are saved, and the containers with them", func() bool {
		all, _ := filepath.Glob(c.Docker.Images + "/*/fscheckpoint.pb")
		if len(all) != 1 {
			return false
		}
		info, err := os.Stat(all[0])
		return err == nil && info.ModTime().After(began.Add(time.Second))
	})
	// One with a login has them too, and changes nothing of them
	same(t, "with a login", a.works(lend(t, a, "docker run --rm mine; docker rmi -f mine >/dev/null; sleep 3", c.Folder)), made)
	a.cmd.Process.Kill()
	a.cmd.Wait()
	gone(t, c.Dir, "runsc\x00--root="+os.Getenv("HOME"))
	if err := a.box.Close(); err != nil {
		t.Error(err)
	}

	c.Dir += "-2"
	os.Remove(c.Folder + "/alive")
	b := start(t, c)
	if got := b.works("docker build -q -t again . >/dev/null; docker run --rm mine; docker run --rm again; docker ps -aq"); got != made+"\n"+made {
		t.Errorf("%q, and before it was %q", got, made)
	}
	if _, err := os.Stat(c.Folder + "/alive"); err == nil {
		t.Error("a container of the agent before ran")
	}
	// Broken ones are only gone
	files, _ := filepath.Glob(c.Docker.Images + "/*/*")
	for _, f := range files {
		os.WriteFile(f, []byte("broken"), 0o600)
	}
	c.Dir += "-3"
	if got := start(t, c).works("docker images -q"); got != "" {
		t.Error(got)
	}
	// It comes back when it was killed
	b.works("pkill -9 runsc; sleep 1; docker version")
}
