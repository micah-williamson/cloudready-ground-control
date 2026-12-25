// Package commands recognises what a command of an agent is about, such as a commit or a deploy, so that the right permission counts for it. Look is
// for commands of bash, and LookPowerShell for those of PowerShell.
//
// It goes by the words of the command. A script with another name isn't recognised, and nothing here keeps anybody from anything: that is up to the
// sandbox. What it gets wrong is a question too many, or a deploy that wasn't seen.
package commands

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// Found is all that a command does, as far as its words say.
type Found struct {
	// Push, PullRequest and Merge change what is on a remote. Outpost has tools for these.
	Push, PullRequest, Merge bool
	Deploy                   bool
	// Commit makes commits or branches. Work only changes which files and changes are at hand, such as "git add".
	Commit, Work bool
	// Read only looks at something, and starts no other program.
	Read bool
	// Other is everything else that runs.
	Other bool
	// Deploys and Commits are the parts of the command that make it a Deploy or a Commit, as they are written there, for the person to see. What isn't
	// written so, such as with "\" in a word, is left out.
	Deploys, Commits []string
	// The words of those that aren't looked up in the text yet.
	deploys, commits [][]string
}

func (f *Found) and(o Found) {
	f.Push = f.Push || o.Push
	f.PullRequest = f.PullRequest || o.PullRequest
	f.Merge = f.Merge || o.Merge
	f.Deploy = f.Deploy || o.Deploy
	f.Commit = f.Commit || o.Commit
	f.Work = f.Work || o.Work
	f.Read = f.Read || o.Read
	f.Other = f.Other || o.Other
	f.Deploys, f.Commits = append(f.Deploys, o.Deploys...), append(f.Commits, o.Commits...)
	f.deploys, f.commits = append(f.deploys, o.deploys...), append(f.commits, o.commits...)
}

// longestPart is how long one of Deploys and Commits can be.
const longestPart = 100

// written finds the words that made it a Deploy or a Commit in the text that they are from.
func (f *Found) written(text string) {
	find := func(parts []string, all [][]string) []string {
		for _, words := range all {
			if part := piece(text, words); part != "" && !slices.Contains(parts, part) {
				parts = append(parts, part)
			}
		}
		return parts
	}
	f.Deploys, f.Commits = find(f.Deploys, f.deploys), find(f.Commits, f.commits)
	f.deploys, f.commits = nil, nil
}

// piece is the shortest part of the text from the first of the words to the last one, within one command and one line. Empty when there is none.
func piece(text string, words []string) string {
	first, last := words[0], words[len(words)-1]
	for from := 0; first != "" && from < len(text); {
		i := strings.Index(text[from:], first)
		if i < 0 {
			break
		}
		i += from
		from = i + 1
		end := i + len(first)
		if len(words) > 1 {
			j := strings.Index(text[end:], last)
			if j < 0 {
				break
			}
			end += j + len(last)
		}
		part := text[i:end]
		if !strings.ContainsAny(part, "\r\n;|&") && strings.Count(part, `"`)%2 == 0 && strings.Count(part, "'")%2 == 0 && utf8.RuneCountInString(part) <= longestPart {
			return part
		}
	}
	return ""
}

// deepest is how many commands in commands are followed, as in sh -c "sh -c …".
const deepest = 8

// Look says what is in a command.
func Look(command string) Found { return shown(look(command, 0), command) }

// Called is Look for a program with its arguments.
func Called(argv []string) Found { return call(argv, 0) }

// shown keeps of Deploys and Commits what is in the command itself: a part of a command in a command can be written in another way.
func shown(f Found, command string) Found {
	elsewhere := func(part string) bool { return !strings.Contains(command, part) }
	f.Deploys, f.Commits = slices.DeleteFunc(f.Deploys, elsewhere), slices.DeleteFunc(f.Commits, elsewhere)
	slices.Sort(f.Deploys)
	slices.Sort(f.Commits)
	f.Deploys, f.Commits = slices.Compact(f.Deploys), slices.Compact(f.Commits)
	return f
}

func look(text string, depth int) (f Found) {
	if depth > deepest {
		return Found{Other: true}
	}
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(text), "")
	if err != nil { // such as one for PowerShell
		return roughly(text)
	}
	syntax.Walk(file, func(n syntax.Node) bool {
		switch n := n.(type) {
		case *syntax.CallExpr:
			args := words(n.Args)
			if len(n.Assigns) > 0 { // variables can make a program start another one, also those that come after it
				f.Other = true
			}
			called := call(args, depth)
			called.written(text[n.Pos().Offset():min(int(n.End().Offset()), len(text))])
			f.and(called)
		case *syntax.Redirect:
			f.Other = f.Other || writes(n)
		case *syntax.FuncDecl, *syntax.CoprocClause, *syntax.DeclClause:
			f.Other = true
		case *syntax.TestClause, *syntax.ArithmCmd, *syntax.ArithmExp, *syntax.LetClause: // bash runs a command in the text of a number: a[$(…)]
			f.Other = true
		case *syntax.ParamExp:
			f.Other = f.Other || n.Index != nil || n.Slice != nil || n.Exp != nil && n.Exp.Op == syntax.OtherParamOps
		}
		return true
	})
	return f
}

// writes says whether a redirect changes a file.
func writes(r *syntax.Redirect) bool {
	switch r.Op {
	case syntax.RdrIn, syntax.Hdoc, syntax.DashHdoc, syntax.WordHdoc, syntax.DplIn, syntax.DplOut:
		return false
	}
	return r.Word == nil || r.Word.Lit() != "/dev/null"
}

// unknown stands for a word that is only known when the command runs, such as "$x".
const unknown = "\x00"

func words(all []*syntax.Word) (args []string) {
	for _, w := range all {
		known := true
		syntax.Walk(w, func(n syntax.Node) bool {
			switch n.(type) {
			case *syntax.ParamExp, *syntax.CmdSubst, *syntax.ProcSubst, *syntax.ArithmExp:
				known = false
			}
			return known
		})
		if known {
			// Without the names of files, "*" stays as it is
			if fields, err := expand.Fields(&expand.Config{Env: expand.ListEnviron()}, w); err == nil {
				args = append(args, fields...)
				continue
			}
		}
		args = append(args, unknown)
	}
	return args
}

// Programs that only start what comes after them.
var starters = []string{"env", "timeout", "nohup", "nice", "ionice", "command", "builtin", "exec", "time", "stdbuf", "setsid", "xargs", "sudo", "doas", "npx", "bunx",
	"pnpx", "uvx", "caffeinate", "watch", "parallel", "wsl", "winpty", "call"}

var shells = []string{"sh", "bash", "zsh", "dash", "ksh", "fish"}

// Programs that run a file, which can have a name that says what it is for.
var runners = []string{"node", "deno", "bun", "tsx", "ts-node", "python", "python3", "ruby", "perl", "php", "source", ".", "invoke-item", "ii"}

var reads = []string{"ls", "cat", "head", "tail", "wc", "pwd", "grep", "cd", "true", "echo", "test", "[", "which", "basename", "dirname"}

var (
	assignment = regexp.MustCompile(`^\w+=`)
	duration   = regexp.MustCompile(`^\d+(\.\d+)?[smhd]?$`)
	runs       = regexp.MustCompile(`^-[a-zA-Z]*c$`)
	// A name with one of these words in it, as in "scripts/deploy-prod.sh" or "deploy:prod"
	live  = regexp.MustCompile(`(?i)(^|[^a-z])(deploy|publish)([^a-z]|$)|(^|[a-z0-9])(Deploy|Publish)`)
	tried = regexp.MustCompile(`(?i)(^|[^a-z])(test|tests|spec)([^a-z]|$)`)
)

func goesLive(name string) bool {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	return (live.MatchString(name) || name == "release") && !tried.MatchString(name)
}

func call(args []string, depth int) (f Found) {
	if len(args) == 0 {
		return f
	}
	if depth > deepest {
		return Found{Other: true}
	}
	file := strings.TrimSuffix(path.Base(strings.ReplaceAll(args[0], `\`, "/")), ".exe")
	name := program(file)
	rest := args[1:]
	switch {
	case name == "cmd":
		f.Other = true
		f.and(commandPrompt(rest, depth+1))
	case name == "powershell" || name == "pwsh":
		f.Other = true
		f.and(toPowerShell(rest, depth+1))
	case name == "invoke-expression" || name == "iex":
		f.Other = true
		f.and(powershell(strings.Join(values(rest), " "), depth+1))
	case name == "start-process" || name == "saps" || name == "start":
		f.Other = true
		f.and(startProcess(rest, depth+1))
	case slices.Contains(starters, name):
		f.Other = true
		started(rest, depth, &f)
	case slices.Contains(shells, name):
		f.Other = true
		for i, a := range rest {
			if runs.MatchString(a) && i+1 < len(rest) {
				f.and(look(rest[i+1], depth+1))
				return f
			}
		}
		f.goes(first(rest))
	case name == "eval":
		f.Other = true
		f.and(look(strings.Join(rest, " "), depth+1))
	case slices.Contains(runners, name):
		f.Other = true
		f.goes(first(rest))
	case name == "git":
		return git(rest)
	case name == "gh":
		return hub(rest)
	case (name == "test" || name == "[") && slices.ContainsFunc(rest, func(a string) bool { return a == "-v" || strings.Contains(a, "[") || strings.Contains(a, unknown) }):
		f.Other = true
	case name == args[0] && slices.Contains(reads, name): // and not a file of the project with that name
		return Found{Read: true}
	default:
		f.Other = true
		if goesLive(file) {
			f.deploying(args[0])
		} else if word, ok := deploys(name, rest); ok {
			f.deploying(args[0], word)
		}
		if slices.Contains([]string{"npm", "pnpm", "yarn"}, name) && len(rest) > 1 && slices.Contains([]string{"exec", "dlx", "x"}, first(rest)) {
			started(rest[slices.Index(rest, first(rest))+1:], depth, &f)
		}
	}
	return f
}

// deploying says that it is a Deploy, because of these words.
func (f *Found) deploying(words ...string) {
	f.Deploy = true
	f.deploys = append(f.deploys, words)
}

// goes is deploying when the name of a script says that it goes live.
func (f *Found) goes(script string) {
	if goesLive(script) {
		f.deploying(script)
	}
}

// program is the name of a program without what Windows adds to it. There, upper and lower case don't matter.
func program(file string) string {
	name := strings.ToLower(file)
	for _, ending := range []string{".exe", ".cmd", ".bat", ".com"} {
		if short, ok := strings.CutSuffix(name, ending); ok {
			return short
		}
	}
	return name
}

// started finds the command that another one starts, behind the options of that one.
func started(args []string, depth int, f *Found) {
	found := false
	for i, a := range args {
		name := program(path.Base(strings.ReplaceAll(a, `\`, "/")))
		plain := !strings.HasPrefix(a, "-") && !assignment.MatchString(a) && !duration.MatchString(a)
		// An option can have a value of its own, so what is known counts further behind too
		if plain && !found || name == "git" || name == "gh" || slices.Contains(shells, name) {
			f.and(call(args[i:], depth+1))
			found = true
		}
	}
}

// first is the first word that isn't an option.
func first(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

func has(args []string, any ...string) bool {
	return slices.ContainsFunc(args, func(a string) bool { return slices.Contains(any, a) })
}

// starting says whether one of the words starts like that.
func starting(args []string, any ...string) bool {
	return slices.ContainsFunc(args, func(a string) bool {
		return slices.ContainsFunc(any, func(p string) bool { return strings.HasPrefix(a, p) })
	})
}

// oddOption finds options of git that write a file or start another program. git also takes the beginning of a name, such as --upload-p.
func oddOption(a string) bool {
	name, _, _ := strings.Cut(a, "=")
	return len(name) > 2 && slices.ContainsFunc([]string{"--output", "--open-files-in-pager", "--ext-diff", "--textconv", "--upload-pack", "--exec"}, func(o string) bool {
		return strings.HasPrefix(o, name)
	})
}

func git(args []string) (f Found) {
	odd := false // options in front can make git start other programs
	i := 0
	for ; i < len(args) && strings.HasPrefix(args[i], "-"); i++ {
		switch args[i] {
		case "--no-pager", "-P", "--no-optional-locks", "--version", "--help":
		case "-c", "-C", "--git-dir", "--work-tree", "--namespace", "--exec-path", "--config-env":
			odd = true
			setting := args[i] == "-c" || args[i] == "--config-env" // the others have a folder or a name after them, which can have any word in it
			i++
			if setting && i < len(args) && strings.Contains(args[i], "push") {
				f.Push = true // such as an alias
			}
		default:
			odd = true
		}
	}
	if i >= len(args) {
		f.Read, f.Other = !odd, odd
		return f
	}
	sub, rest := args[i], args[i+1:]
	f.Other = odd
	switch sub {
	case "push", "send-pack", "http-push":
		f.Push = true
	case "status", "log", "diff", "show", "blame", "rev-parse", "ls-files", "ls-tree", "describe", "shortlog", "rev-list", "merge-base", "name-rev", "for-each-ref",
		"grep", "reflog", "count-objects", "fetch", "ls-remote", "version", "help":
		// These can write a file, or start another program
		if starting(rest, "-O", unknown) || slices.ContainsFunc(rest, oddOption) {
			f.Other = true
		} else {
			f.Read = true
		}
	case "branch", "tag":
		if first(rest) == "" || has(rest, "--list", "-l", "--contains", "--merged", "--no-merged", "--points-at") {
			f.Read = true
		} else {
			f.Commit = true
		}
	case "remote", "stash", "worktree":
		if has([]string{first(rest)}, "", "list", "show", "get-url") && !(sub == "stash" && first(rest) == "") {
			f.Read = true
		} else if sub == "remote" {
			f.Other = true
		} else {
			f.Work = sub == "stash"
			f.Commit = sub == "worktree"
		}
	case "commit", "merge", "cherry-pick", "revert", "am", "pull", "commit-tree", "update-ref", "init", "notes":
		f.Commit = true
	case "rebase":
		f.Commit = true
		f.Other = f.Other || starting(rest, "-x", "--exec", "-i", "--interactive")
	case "switch", "checkout":
		f.Commit = starting(rest, "-c", "-C", "--create", "--force-create", "-b", "-B", "--orphan")
		f.Work = !f.Commit
	case "add", "rm", "mv", "restore", "reset", "clean", "apply":
		f.Work = true
	default:
		f.Other = true
	}
	if f.Commit {
		f.commits = append(f.commits, []string{"git", sub})
	}
	return f
}

func hub(args []string) Found {
	what := strings.Join(args[:min(len(args), 2)], " ")
	switch {
	case what == "pr create":
		return Found{PullRequest: true}
	case what == "pr merge":
		return Found{Merge: true}
	case what == "release create" || what == "workflow run":
		f := Found{Other: true}
		f.deploying("gh", args[1])
		return f
	case first(args) == "api" && slices.ContainsFunc(args, func(a string) bool { return strings.HasSuffix(a, "/merge") || strings.HasSuffix(a, "/merges") }):
		return Found{Merge: true}
	}
	return Found{Other: true}
}

// For each program, the words that go live. The first ones that aren't options are compared: "kubectl -n shop apply" has one in between.
var tools = map[string][]string{
	"terraform": {"apply", "destroy"}, "tofu": {"apply", "destroy"}, "terragrunt": {"apply", "destroy", "run-all"}, "pulumi": {"up", "update", "destroy"},
	"cdk": {"deploy", "destroy", "publish-assets"}, "sst": {"deploy", "remove"}, "serverless": {"deploy", "remove"}, "sls": {"deploy", "remove"}, "sam": {"deploy", "delete", "sync"},
	"kubectl": {"apply", "create", "delete", "replace", "patch", "edit", "scale", "set", "rollout", "run", "expose", "drain"},
	"helm":    {"install", "upgrade", "uninstall", "rollback"}, "netlify": {"deploy"}, "wrangler": {"deploy", "publish", "rollback"}, "firebase": {"deploy"},
	"fly": {"deploy", "launch", "scale"}, "flyctl": {"deploy", "launch", "scale"}, "railway": {"up", "deploy", "redeploy"}, "eb": {"deploy", "create", "terminate"},
	"heroku": {"container:release", "releases:rollback", "pipelines:promote"}, "gcloud": {"deploy", "delete"}, "az": {"deploy", "up", "delete"}, "cap": {"deploy"},
	"cdk-assets": {"publish"}, "skaffold": {"run", "deploy"}, "argocd": {"sync"},
	"cargo": {"publish"}, "poetry": {"publish"}, "uv": {"publish"}, "hatch": {"publish"}, "twine": {"upload"}, "gem": {"push"}, "goreleaser": {"release"},
	"npm": {"publish", "unpublish"}, "pnpm": {"publish", "deploy"}, "yarn": {"publish"}, "bun": {"publish"}, "lerna": {"publish"}, "changeset": {"publish"},
}

var changes = regexp.MustCompile(`^(create|update|delete|put|deploy|start|stop|terminate|run|publish|invoke|execute|send|modify|attach|detach|remove|register|deregister)(-|$)`)

// deploys says whether this program goes live with these arguments, and which of them says so, besides the name of the program.
func deploys(name string, args []string) (word string, ok bool) {
	plain := []string{}
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			plain = append(plain, a)
		}
	}
	at := plain[:min(len(plain), 4)]
	// the first of the words that fits
	one := func(words []string, fits func(string) bool) (string, bool) {
		if i := slices.IndexFunc(words, fits); i >= 0 {
			return words[i], true
		}
		return "", false
	}
	listed := func(a string) bool { return slices.Contains(tools[name], a) }
	if word, ok := Uploads(name, args); ok {
		return word, true
	}
	switch name {
	case "make", "just", "task", "rake", "gulp", "grunt", "mage", "ant", "mvn", "gradle", "gradlew", "mvnw":
		return one(plain, goesLive)
	case "vercel":
		return "", !has(at[:min(len(at), 1)], "dev", "build", "env", "ls", "list", "logs", "inspect", "whoami", "link", "pull", "help") && !has(args, "--help", "--version")
	case "ansible-playbook":
		return "", !has(args, "--check", "--syntax-check")
	case "aws":
		if len(at) > 1 && at[0] == "s3" {
			return at[1], has(at[1:2], "sync", "cp", "rm", "mv", "rb", "mb")
		}
		if len(at) > 1 {
			return one(at[1:], changes.MatchString)
		}
		return "", false
	case "npm", "pnpm", "yarn", "bun":
		if len(plain) > 1 && has(plain[:1], "run", "run-script", "rum") {
			return plain[1], goesLive(plain[1])
		}
		if name == "yarn" || name == "pnpm" || name == "bun" { // They run a script without "run" too
			script := first(plain)
			return script, goesLive(script)
		}
	}
	return one(at, listed)
}

// Programs that upload images, besides Docker and those that take the same words.
var registries = map[string][]string{
	"skopeo": {"copy", "sync", "delete"}, "crane": {"push", "copy", "cp", "append", "mutate", "rebase", "tag", "delete"}, "oras": {"push", "copy", "cp", "attach", "tag", "delete"},
	"regctl": {"copy", "cp", "import", "mod", "put", "delete"}, "ko": {"build", "publish", "apply", "create", "resolve"}, "buildctl": nil,
	"docker": nil, "podman": nil, "nerdctl": nil, "buildah": nil, "docker-compose": nil, "podman-compose": nil, "docker-buildx": nil, "buildx": nil,
}

// Uploads says whether an image or a part of it goes to a registry, and which word says so. All words count and not only the first ones, because there can
// be any number of options with values before that one, and a build can push as well.
func Uploads(name string, args []string) (word string, ok bool) {
	words, known := registries[name]
	if !known {
		return "", false
	}
	for i, a := range args {
		if a == "push" || slices.Contains(words, a) || a == "create" && slices.Contains(args[:i], "imagetools") ||
			a == "--push" || strings.HasPrefix(a, "--push=") && a != "--push=false" {
			return a, true
		}
		option, value, has := strings.Cut(a, "=")
		if !has && i+1 < len(args) {
			value = args[i+1]
		}
		if strings.HasPrefix(a, "-o") && a != "-o" { // such as -otype=registry
			option, value = "-o", a[2:]
		}
		if slices.Contains([]string{"-o", "--output", "--cache-to", "--export-cache"}, option) && (strings.Contains(value, "registry") || strings.Contains(value, "push")) {
			return a, true
		}
	}
	return "", false
}

var (
	pushes = regexp.MustCompile(`(?i)\bgit(\.exe)?\s([^;|&\n]*\s)?["']?push\b`)
	begins = regexp.MustCompile(`[;|&\n{}()]+`)
)

// roughly is for what isn't written for bash. Then the words between the usual separators have to do.
func roughly(text string) Found {
	f := Found{Other: true, Push: pushes.MatchString(text)}
	for _, part := range begins.Split(text, -1) {
		args := strings.Fields(strings.NewReplacer(`"`, "", `'`, "", "`", "").Replace(part))
		called := call(args, deepest)
		called.written(part)
		f.and(called)
	}
	return f
}
