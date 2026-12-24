package docker

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/commands"
)

// plan is what a command becomes.
type plan struct {
	program string // docker or docker-buildx
	args    []string
	push    bool   // it uploads an image
	others  bool   // it may need the programs for other platforms
	login   bool   // it stores a login
	config  string // from --config
	words   bool   // it only says something about itself, and needs no daemon
}

// What can be used as it is. A plan is made of the others below, and what isn't in either says that it doesn't work.
var works = []string{"images", "inspect", "tag", "pull", "start", "stop", "restart", "kill", "rm", "rmi", "ps", "logs", "exec", "attach", "cp", "wait", "version", "info",
	"history", "save", "load", "import", "export", "commit", "diff", "top", "stats", "port", "rename", "pause", "unpause", "update", "events", "search", "logout"}

// The same for the commands that have others in them.
var worksIn = map[string][]string{
	"image":     {"ls", "list", "inspect", "tag", "pull", "rm", "remove", "prune", "history", "save", "load", "import"},
	"container": {"ls", "list", "ps", "inspect", "start", "stop", "restart", "kill", "rm", "remove", "logs", "exec", "attach", "cp", "wait", "commit", "diff", "top", "stats", "port", "rename", "pause", "unpause", "update", "export", "prune"},
	"builder":   {"prune"},
	"volume":    {"create", "inspect", "ls", "list", "prune", "rm", "remove"},
	"network":   {"ls", "list", "inspect"},
	"system":    {"df", "events", "info", "prune"},
	"manifest":  {"inspect", "create", "annotate", "rm"},
	"buildx":    {"version", "ls", "inspect", "du", "prune"},
}

// refusal is something that doesn't work here, said so that the agent knows what to do instead.
type refusal struct{ text string }

func (r refusal) Error() string { return r.text }

func refuse(format string, values ...any) error { return refusal{fmt.Sprintf(format, values...)} }

const instead = "This Docker of Outpost is only for the agent, and can build, run and push images"

// look says what becomes of the arguments of `docker`. folder is that of the agent, and proxy has variables for what runs in an image.
func look(args []string, in Inside, proxy []string) (p plan, err error) {
	p.program = "docker"
	front := []string{}
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		name, value, has := strings.Cut(args[0], "=")
		args = args[1:]
		take := func() error {
			if !has {
				if len(args) == 0 {
					return refuse("%s needs a value.", name)
				}
				value, args = args[0], args[1:]
			}
			return nil
		}
		switch name {
		case "-v", "--version", "--help", "-h":
			p.words = true
			front = append(front, name)
		case "-D", "--debug":
			front = append(front, name)
		case "-l", "--log-level":
			if err := take(); err != nil {
				return p, err
			}
			front = append(front, "--log-level="+value)
		case "--config":
			if err := take(); err != nil {
				return p, err
			}
			p.config = value
		default: // --host, --context and the options for encryption lead to another Docker
			return p, refuse("`docker %s` doesn't work here. %s, and no other Docker can be reached.", name, instead)
		}
	}
	if len(args) == 0 {
		p.args, p.words = front, true
		return p, nil
	}
	name, rest := args[0], args[1:]
	if name == "help" || slices.Contains(rest, "--help") && name != "run" && name != "exec" && name != "create" {
		p.words = true
	}
	whole := name
	if in := worksIn[name]; in != nil || name == "buildx" {
		if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
			p.words = true
		} else {
			whole = name + " " + rest[0]
			if slices.Contains(in, rest[0]) {
				p.args = slices.Concat(front, args)
				if name == "buildx" {
					p.program, p.args = "docker-buildx", rest
				}
				return p, nil
			}
			rest = rest[1:]
		}
	}
	p.args = slices.Concat(front, args)
	switch {
	case p.words:
		if name == "buildx" {
			p.program, p.args = "docker-buildx", rest
		}
	case slices.Contains([]string{"build", "image build", "builder build", "buildx build", "buildx b"}, whole):
		p.program = "docker-buildx"
		p.args = slices.Concat([]string{"build", "--network=host"}, buildArgs(proxy), rest)
		_, p.push = commands.Uploads("docker", rest)
		p.others = elsewhere(rest)
	case whole == "run" || whole == "create" || whole == "container run" || whole == "container create":
		options, image, err := split(rest)
		if err != nil {
			return p, err
		}
		if len(image) == 0 {
			p.words = true // Docker says what is missing
			return p, nil
		}
		if options, err = running(options, in, proxy); err != nil {
			return p, err
		}
		p.args = slices.Concat(front, strings.Fields(whole), options.args(), image)
	case whole == "push" || whole == "image push" || whole == "manifest push":
		p.push = true
	case whole == "buildx imagetools":
		p.program, p.args = "docker-buildx", args[1:]
		p.push = first(rest) != "inspect"
	case whole == "login":
		p.login = true
	case slices.Contains(works, whole):
	default:
		return p, refuse("`docker %s` doesn't work here. %s. There are no networks, Compose or other builders.", whole, instead)
	}
	return p, nil
}

func first(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

func buildArgs(proxy []string) (args []string) {
	for _, e := range proxy {
		args = append(args, "--build-arg="+e)
	}
	return args
}

var platform = regexp.MustCompile(`\b(amd64|x86_64|arm64|aarch64|arm/v\d|386|ppc64le|riscv64|s390x)\b`)

// foreign says whether another platform than that of the computer is named in a text.
func foreign(text string) bool {
	own := map[string][]string{"amd64": {"amd64", "x86_64"}, "arm64": {"arm64", "aarch64"}}[runtime.GOARCH]
	return slices.ContainsFunc(platform.FindAllString(text, -1), func(p string) bool { return !slices.Contains(own, p) })
}

// elsewhere says whether a build is for another platform, by its options or by what its Dockerfile says.
func elsewhere(args []string) bool {
	if foreign(os.Getenv("DOCKER_DEFAULT_PLATFORM")) {
		return true
	}
	files, folder := []string{}, ""
	for i, a := range args {
		name, value, has := strings.Cut(a, "=")
		if !has && i+1 < len(args) {
			value = args[i+1]
		}
		switch name {
		case "--platform":
			if foreign(value) {
				return true
			}
		case "-f", "--file":
			files = append(files, value)
		}
		if info, err := os.Stat(a); err == nil && info.IsDir() {
			folder = a
		}
	}
	if len(files) == 0 && folder != "" {
		files = []string{filepath.Join(folder, "Dockerfile")}
	}
	for _, file := range files {
		if file == "-" {
			continue
		}
		f, err := os.Open(file)
		if err != nil {
			continue
		}
		defer f.Close()
		for lines := bufio.NewScanner(f); lines.Scan(); {
			if line := lines.Text(); strings.Contains(line, "--platform") && foreign(line) {
				return true
			}
		}
	}
	return false
}

// option is one of `docker run`. Those that take no value have none.
type option struct {
	name, value string
	has         bool
}

type options []option

func (all options) args() (args []string) {
	for _, o := range all {
		switch {
		case !o.has:
			args = append(args, o.name)
		case strings.HasPrefix(o.name, "--"):
			args = append(args, o.name+"="+o.value)
		default:
			args = append(args, o.name, o.value)
		}
	}
	return args
}

// Those of `docker run` and `docker create` without a value. All others have one.
var switches = []string{"--detach", "--init", "--interactive", "--no-healthcheck", "--oom-kill-disable", "--privileged", "--publish-all", "--quiet", "--read-only",
	"--rm", "--sig-proxy", "--tty", "--disable-content-trust", "--use-api-socket", "--help"}

const shortSwitches = "ditPq"

// split takes the options off. What is left starts with the image.
func split(args []string) (all options, rest []string, err error) {
	for len(args) > 0 {
		a := args[0]
		if a == "--" {
			return all, args[1:], nil
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			return all, args, nil
		}
		args = args[1:]
		next := func(name string) error {
			if len(args) == 0 {
				return refuse("%s needs a value.", name)
			}
			all, args = append(all, option{name, args[0], true}), args[1:]
			return nil
		}
		if strings.HasPrefix(a, "--") {
			name, value, has := strings.Cut(a, "=")
			switch {
			case has:
				all = append(all, option{name, value, true})
			case slices.Contains(switches, name):
				all = append(all, option{name: name})
			default:
				if err := next(name); err != nil {
					return nil, nil, err
				}
			}
			continue
		}
		for i := 1; i < len(a); i++ { // Several can be in one, such as -it and -itv.:/app
			name, more := "-"+a[i:i+1], a[i+1:]
			if strings.Contains(shortSwitches, a[i:i+1]) && !strings.HasPrefix(more, "=") {
				all = append(all, option{name: name})
				continue
			}
			if more != "" {
				all = append(all, option{name, strings.TrimPrefix(more, "="), true})
			} else if err := next(name); err != nil {
				return nil, nil, err
			}
			break
		}
	}
	return all, nil, nil
}

// running changes the options of `docker run` so that they work here, and refuses those that would do something else than they say.
func running(all options, in Inside, proxy []string) (options, error) {
	network, mounted := false, false
	for _, o := range all {
		switch o.name {
		case "--network", "--net":
			if network = true; o.value != "host" && o.value != "none" {
				return nil, refuse("Containers here have the network of your sandbox (--network host, which is the default) or none (--network none). `%s` doesn't work.", o.value)
			}
		case "-p", "--publish", "-P", "--publish-all":
			return nil, refuse("Ports of a container can't be published here, and don't have to be: it has the network of your sandbox, so its server is at 127.0.0.1 with its own port. Take that port, and leave out %s.", o.name)
		case "--use-api-socket":
			return nil, refuse("%s doesn't work here.", o.name)
		case "--platform":
			if foreign(o.value) {
				return nil, refuse("Containers here only run for linux/%s. Images for %s can be built, and not started.", runtime.GOARCH, o.value)
			}
		case "-v", "--volume":
			from, _, has := strings.Cut(o.value, ":")
			if !has || !strings.ContainsAny(from, "/.~") { // One without a name, or the name of a volume
				continue
			}
			if err := mountable(from, in.Folder); err != nil {
				return nil, err
			}
			mounted = true
		case "--mount":
			kind, from := "volume", ""
			for field := range strings.SplitSeq(o.value, ",") {
				key, value, _ := strings.Cut(field, "=")
				switch strings.ToLower(strings.Trim(key, `" `)) {
				case "type":
					kind = strings.ToLower(strings.Trim(value, `" `))
				case "source", "src":
					from = strings.Trim(value, `"`)
				}
			}
			if kind == "bind" {
				if err := mountable(from, in.Folder); err != nil {
					return nil, err
				}
				mounted = true
			}
		}
	}
	if !network {
		all = append(all, option{"--network", "host", true})
	}
	// Whoever runs as the person's own user wants the files that it makes in a mounted folder to be theirs. Here, that is root of the container
	for i, o := range all {
		if user, _, _ := strings.Cut(o.value, ":"); mounted && (o.name == "-u" || o.name == "--user") && user == fmt.Sprint(os.Getuid()) {
			all[i].value = "0:0"
		}
	}
	for _, e := range proxy {
		all = append(options{{"--env", e, true}}, all...) // in front, so that one of the agent counts
	}
	return all, nil
}

// mountable says whether containers can have that path. Docker would make an empty folder in its place, and nobody would know why.
func mountable(path, folder string) error {
	full, err := filepath.Abs(path)
	if err == nil {
		full, err = reached(full)
	}
	if err != nil {
		return err
	}
	for _, open := range []string{folder, "/tmp"} {
		if rel, err := filepath.Rel(open, full); err == nil && filepath.IsLocal(rel) {
			return nil
		}
	}
	return refuse("%s can't be mounted: containers only get what is in %s and in /tmp.", path, folder)
}

// reached follows the links in a path, as far as it is there.
func reached(path string) (string, error) {
	to, err := filepath.EvalSymlinks(path)
	if err == nil || !errors.Is(err, os.ErrNotExist) || filepath.Dir(path) == path {
		return to, err
	}
	if _, err := os.Lstat(path); err == nil {
		return "", refuse("%s leads to something that isn't there.", path)
	}
	above, err := reached(filepath.Dir(path))
	return filepath.Join(above, filepath.Base(path)), err
}
