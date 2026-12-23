// Package remote pushes, fetches, and makes pull requests for an agent, with the login of the person. The sandbox hides that login from the agent.
//
// All of it runs outside of the sandbox, so nothing that an agent wrote may have a say in it. A repository can name programs that git then starts. So
// git never runs in the folder of a product here. It works in a repository of its own, and only takes commits from a copy of the one in the folder, see
// copy.go. The addresses are those that were in the folder before the agent started.
package remote

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"mvdan.cc/sh/v3/syntax"

	"github.com/oknormal/cloudready-ground-control/internal/protocol"
	"github.com/oknormal/cloudready-ground-control/internal/repositories"
)

// Remotes are those of the folders of one agent.
type Remotes struct {
	own     string // a folder that the agent can't open
	folders []folder
	mu      sync.Mutex // one at a time: they share the repository
}

type folder struct {
	path string
	// odd says that the repository names a program for fetching. No git that is up to date runs it here, but there are older ones.
	odd     bool
	remotes map[string]addresses
	// Where its repository is, which one that is, and how it names objects.
	repository string
	is         os.FileInfo
	format     string
}

type addresses struct{ push, fetch string }

// Action is something that was checked, and not done yet.
type Action struct {
	// Permission is the one that counts for it, and Exact is what will run.
	Permission protocol.Asked
	Exact      string
	Do         func(context.Context) (Done, error)
}

// Done is what the agent hears.
type Done struct {
	Text string
	// Then is a command that the agent has to run in its folder, because nobody else runs git there. It is for bash.
	Then string
	// PowerShell is the same command for PowerShell, where Then isn't one of that too.
	PowerShell string
	// Files are for that command, and have to be put where it finds them. The command has "{}/" and the name for each of them.
	Files map[string]string
}

// Look finds the remotes of the folders, before the agent starts. `own` is an empty folder.
func Look(ctx context.Context, own string, folders []string) (*Remotes, error) {
	r := &Remotes{own: own}
	for _, path := range folders {
		f := folder{path: path, remotes: map[string]addresses{}}
		place, err := repositories.At(path)
		repository := place.Common
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if repository != "" && find("git") != "" {
			f.repository = repository
			if f.is, err = os.Lstat(repository); err != nil {
				return nil, err
			}
			if !regular(filepath.Join(repository, "config")) {
				return nil, fmt.Errorf("%s has no settings, so it isn't a repository of git", repository)
			}
			format, _ := r.git(ctx, "", "config", "--file", filepath.Join(repository, "config"), "--no-includes", "--get", "extensions.objectformat")
			f.format = formatOf(format)
			for _, file := range []string{"config", "config.worktree"} {
				if !regular(filepath.Join(repository, file)) {
					continue
				}
				out, _ := r.git(ctx, "", "config", "--file", filepath.Join(repository, file), "--includes", "--name-only", "--get-regexp", `^remote\..*\.(uploadpack|vcs)$`)
				f.odd = f.odd || out != ""
			}
			// Only this one file, and no others that it names. Without a remote, git gives an error
			out, _ := r.git(ctx, "", "config", "--file", filepath.Join(repository, "config"), "--no-includes", "--null", "--get-regexp", `^remote\..*\.(url|pushurl)$`)
			for entry := range strings.SplitSeq(out, "\x00") {
				key, address, _ := strings.Cut(entry, "\n")
				name, pushes := strings.CutSuffix(strings.TrimPrefix(key, "remote."), ".pushurl")
				name = strings.TrimSuffix(name, ".url")
				a := f.remotes[name]
				switch { // the first of several counts
				case address == "":
					continue
				case pushes:
					a.push = cmp.Or(a.push, address)
				default:
					a.fetch = cmp.Or(a.fetch, address)
				}
				f.remotes[name] = a
			}
		}
		r.folders = append(r.folders, f)
	}
	return r, nil
}

// WithLogin gives the names of remotes that have a login in their address. Every command of an agent can read and use it.
func (r *Remotes) WithLogin() (names []string) {
	for _, f := range r.folders {
		for name, a := range f.remotes {
			for _, address := range []string{a.push, a.fetch} {
				if u, err := url.Parse(address); err == nil && u.User != nil && strings.HasPrefix(u.Scheme, "http") {
					if _, has := u.User.Password(); has || u.User.Username() != "git" {
						names = append(names, name+" in "+filepath.Base(f.path))
						break
					}
				}
			}
		}
	}
	slices.Sort(names)
	return names
}

var (
	nameForm   = regexp.MustCompile(`^[A-Za-z0-9_][\w.-]*$`)
	branchForm = regexp.MustCompile(`^[A-Za-z0-9_][\w./+#@=-]*$`)
	hostForm   = regexp.MustCompile(`^([\w.-]+@)?([\w-][\w.-]+):[^:]`)
	logins     = regexp.MustCompile(`://[^/@\s]+@`)
)

func branchFits(b string) bool {
	return branchForm.MatchString(b) && len(b) <= 250 && b != "HEAD" && !strings.HasPrefix(b, "refs/") && !strings.Contains(b, "..") && !strings.Contains(b, "//") &&
		!strings.Contains(b, "@{") && !strings.HasSuffix(b, "/") && !strings.HasSuffix(b, ".") && !strings.HasSuffix(b, ".lock") && !strings.Contains(b, "/.")
}

// away says that an address leads to another computer. A path on this one is refused: a push there runs the hooks of that repository, and an agent
// can have made it.
func away(address string) bool {
	if strings.HasPrefix(address, "-") {
		return false
	}
	if strings.Contains(address, "://") {
		u, err := url.Parse(address)
		return err == nil && u.Hostname() != "" && !strings.HasPrefix(u.Hostname(), "-") && slices.Contains([]string{"https", "http", "ssh"}, u.Scheme)
	}
	return hostForm.MatchString(address) // such as git@github.com:sam/shop.git. "C:\shop" has only one letter
}

func shown(address string) string { return logins.ReplaceAllString(address, "://") }

func (r *Remotes) find(path, name string) (folder, addresses, error) {
	i := 0
	if path != "" {
		i = slices.IndexFunc(r.folders, func(f folder) bool { return f.path == filepath.Clean(path) })
	}
	if i < 0 {
		return folder{}, addresses{}, errors.New("this isn't one of your folders. Give it as a full path, or leave it out for the first")
	}
	f := r.folders[i]
	if f.odd {
		return f, addresses{}, fmt.Errorf("the settings of git in %s have a program for a remote (uploadpack or vcs). Ground Control doesn't push from such a folder", f.path)
	}
	a, ok := f.remotes[name]
	if !ok {
		return f, a, fmt.Errorf("%s had no remote with this name when you started. One that was added later doesn't count", f.path)
	}
	a.push = cmp.Or(a.push, a.fetch)
	a.fetch = cmp.Or(a.fetch, a.push)
	if !away(a.push) || !away(a.fetch) {
		return f, a, errors.New("Ground Control only works with remotes that have an https, http or ssh address")
	}
	return f, a, nil
}

// Push checks a push of one branch. main, master and the default branch of the remote have a permission of their own.
func (r *Remotes) Push(ctx context.Context, path, name, branch string, replace bool) (*Action, error) {
	f, a, err := r.find(path, name)
	if err != nil {
		return nil, err
	}
	if !branchFits(branch) {
		return nil, errors.New("give the name of one branch, such as fix-login. Tags and deleting branches are up to the person")
	}
	there, main, err := r.there(ctx, a.push)
	if err != nil {
		return nil, err
	}
	action := &Action{Permission: protocol.AskedPullRequest}
	if isMain(branch) || branch == main {
		action.Permission = protocol.AskedPushMain
		if replace {
			return nil, fmt.Errorf("%s is never replaced, only added to", branch)
		}
	}
	if main == "" { // the remote has none, or it isn't there yet: then this can be the one
		action.Permission = protocol.AskedPushMain
	}
	args := []string{"push"}
	if replace {
		args = append(args, "--force-with-lease")
	}
	action.Exact = quoted(append([]string{"git"}, append(args, shown(a.push), branch)...))
	action.Do = func(ctx context.Context) (Done, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		repository, err := r.repository(ctx, f)
		if err != nil {
			return Done{}, err
		}
		if _, err := r.take(ctx, repository, f, "+refs/heads/"+branch+":refs/agent/push"); err != nil {
			return Done{}, fmt.Errorf("the branch %s couldn't be read. Is it there? %w", branch, err)
		}
		commit, err := r.git(ctx, repository, "rev-parse", "--verify", "refs/agent/push")
		if err != nil {
			return Done{}, err
		}
		commit = strings.TrimSpace(commit)
		// Hooks of the folder can't run: this is another repository. Settings of the person that would push more than this branch are off
		push := []string{"-c", "push.followTags=false", "push", "--quiet", "--no-verify", "--recurse-submodules=no"}
		if had := there[branch]; replace && had != "" {
			// What the agent saw last is what may be replaced, so that it doesn't throw away what others pushed since
			seen := ""
			if _, err := r.take(ctx, repository, f, "+refs/remotes/"+name+"/"+branch+":refs/agent/seen"); err == nil {
				seen, _ = r.git(ctx, repository, "rev-parse", "--verify", "refs/agent/seen")
			}
			if strings.TrimSpace(seen) != had {
				return Done{}, errors.New("there are commits on the remote that you haven't fetched. Fetch, look at them, and then try again")
			}
			push = append(push, "--force-with-lease=refs/heads/"+branch+":"+had)
		}
		said, err := r.out(ctx, repository, "https:http:ssh", append(push, "--", a.push, "refs/agent/push:refs/heads/"+branch)...)
		if err != nil {
			return Done{}, err
		}
		return Done{
			Text: strings.TrimSpace(fmt.Sprintf("Pushed %s to %s, at %.12s.\n%s", branch, name, commit, said)),
			Then: fmt.Sprintf("git update-ref refs/remotes/%s/%s %s", name, branch, commit),
		}, nil
	}
	return action, nil
}

func isMain(branch string) bool {
	return slices.Contains([]string{"main", "master"}, strings.ToLower(branch))
}

// there gives the branches of a remote with their commits, and which one is the default.
func (r *Remotes) there(ctx context.Context, address string) (branches map[string]string, main string, err error) {
	out, err := r.out(ctx, "", "https:http:ssh", "ls-remote", "--symref", "--", address, "HEAD", "refs/heads/*")
	if err != nil {
		return nil, "", err
	}
	branches = map[string]string{}
	for line := range strings.Lines(out) {
		what, ref, _ := strings.Cut(strings.TrimSpace(line), "\t")
		if to, symbolic := strings.CutPrefix(what, "ref: refs/heads/"); symbolic && ref == "HEAD" {
			main = to
		} else if b, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
			branches[b] = what
		}
	}
	return branches, main, nil
}

// Fetch gets all branches and tags of a remote. It gives them to the agent in a file, because git can't run in its folder here.
func (r *Remotes) Fetch(ctx context.Context, path, name string) (Done, error) {
	f, a, err := r.find(path, name)
	if err != nil {
		return Done{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	repository, err := r.repository(ctx, f)
	if err != nil {
		return Done{}, err
	}
	// First what is in the folder, so that only the rest has to be given
	if _, err := r.take(ctx, repository, f, "--prune", "+refs/*:refs/folder/*"); err != nil {
		return Done{}, err
	}
	if _, err := r.out(ctx, repository, "https:http:ssh", "fetch", "--quiet", "--prune", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", "--", a.fetch,
		"+refs/heads/*:refs/remote/heads/*", "+refs/tags/*:refs/remote/tags/*"); err != nil {
		return Done{}, err
	}
	list, err := r.git(ctx, repository, "for-each-ref", "--format=%(objectname) %(refname)", "refs/remote", "refs/folder")
	if err != nil {
		return Done{}, err
	}
	has := map[string]string{}
	for line := range strings.Lines(list) {
		commit, ref, _ := strings.Cut(strings.TrimSpace(line), " ")
		has[ref] = commit
	}
	updates, count := []string{}, 0
	for ref, commit := range has {
		if b, ok := strings.CutPrefix(ref, "refs/remote/heads/"); ok && branchFits(b) {
			count++
			if has["refs/folder/remotes/"+name+"/"+b] != commit {
				updates = append(updates, fmt.Sprintf("update refs/remotes/%s/%s %s\n", name, b, commit))
			}
		} else if t, ok := strings.CutPrefix(ref, "refs/remote/tags/"); ok && branchFits(t) && has["refs/folder/tags/"+t] == "" {
			updates = append(updates, fmt.Sprintf("update refs/tags/%s %s\n", t, commit))
		}
	}
	if len(updates) == 0 {
		return Done{Text: fmt.Sprintf("Nothing is new on %s, which has %d branches.", name, count)}, nil
	}
	slices.Sort(updates)
	refs := filepath.Join(r.own, "fetched.refs")
	if err := os.WriteFile(refs, []byte(strings.Join(updates, "")), 0o600); err != nil {
		return Done{}, err
	}
	done := Done{
		Text:  fmt.Sprintf("Fetched %s: %d branches and tags are new or different.", name, len(updates)),
		Then:  "git update-ref --stdin < {}/refs",
		Files: map[string]string{"refs": refs},
	}
	// PowerShell can't give a file to a program as it is: it puts line ends of Windows on each line, which git takes for a part of the name
	done.PowerShell = "Get-Content -LiteralPath {}/refs | ForEach-Object { $one = $_ -split ' '; git update-ref $one[1] $one[2] }"
	bundle := filepath.Join(r.own, "fetched.bundle")
	os.Remove(bundle)
	news, err := r.git(ctx, repository, "rev-list", "--max-count=1", "--glob=refs/remote/*", "--not", "--glob=refs/folder/*")
	if err != nil {
		return Done{}, err
	}
	if strings.TrimSpace(news) != "" {
		if _, err := r.git(ctx, repository, "bundle", "create", "--quiet", bundle, "--glob=refs/remote/*", "--not", "--glob=refs/folder/*"); err != nil {
			return Done{}, err
		}
		done.Files["bundle"] = bundle
		done.Then = "git bundle unbundle {}/bundle > /dev/null && " + done.Then
		done.PowerShell = "git bundle unbundle {}/bundle | Out-Null; if ($LASTEXITCODE -eq 0) { " + done.PowerShell + " }"
	}
	return done, nil
}

// PullRequest checks one on GitHub, for a branch that was pushed.
func (r *Remotes) PullRequest(path, name, branch, base, title, body string, draft bool) (*Action, error) {
	_, a, err := r.find(path, name)
	if err != nil {
		return nil, err
	}
	if !branchFits(branch) || base != "" && !branchFits(base) {
		return nil, errors.New("give the name of the branch, and of the one that it should go into")
	}
	if strings.TrimSpace(title) == "" {
		return nil, errors.New("it needs a title")
	}
	repository, err := onHub(a.push)
	if err != nil {
		return nil, err
	}
	args := []string{"pr", "create", "--repo", repository, "--head", branch, "--title=" + title, "--body=" + body}
	if base != "" {
		args = append(args, "--base", base)
	}
	if draft {
		args = append(args, "--draft")
	}
	return &Action{Permission: protocol.AskedPullRequest, Exact: quoted(append([]string{"gh"}, args...)), Do: func(ctx context.Context) (Done, error) {
		if find("gh") == "" {
			link := url.URL{Scheme: "https", Path: "/" + repository + "/compare/"}
			link.Host, link.Path, _ = strings.Cut(repository, "/")
			link.Path = "/" + link.Path + "/compare/"
			if base != "" {
				link.Path += base + "..."
			}
			link.Path += branch
			link.RawQuery = url.Values{"expand": {"1"}, "title": {title}}.Encode()
			return Done{Text: "There is no pull request yet: GitHub's program \"gh\" isn't installed on this computer. Give the person this link, where they can create it: " + link.String()}, nil
		}
		said, err := r.hub(ctx, args...)
		return Done{Text: "Created: " + said}, err
	}}, nil
}

// Merge checks merging a pull request. It is as much as a push to main.
func (r *Remotes) Merge(path, name string, number int, how string) (*Action, error) {
	_, a, err := r.find(path, name)
	if err != nil {
		return nil, err
	}
	how = cmp.Or(how, "merge")
	if number < 1 || !slices.Contains([]string{"merge", "squash", "rebase"}, how) {
		return nil, errors.New("give the number of a pull request, and merge, squash or rebase")
	}
	repository, err := onHub(a.push)
	if err != nil {
		return nil, err
	}
	args := []string{"pr", "merge", fmt.Sprint(number), "--repo", repository, "--" + how}
	return &Action{Permission: protocol.AskedPushMain, Exact: quoted(append([]string{"gh"}, args...)), Do: func(ctx context.Context) (Done, error) {
		if find("gh") == "" {
			return Done{}, errors.New("GitHub's program \"gh\" isn't installed on this computer, so the person has to merge it")
		}
		said, err := r.hub(ctx, args...)
		return Done{Text: strings.TrimSpace("Merged. " + said)}, err
	}}, nil
}

// onHub is a repository as gh wants it: host/owner/name.
func onHub(address string) (string, error) {
	host, path := "", ""
	if u, err := url.Parse(address); err == nil && strings.Contains(address, "://") {
		host, path = u.Hostname(), u.Path
	} else if at := strings.Index(address, ":"); at > 0 {
		host, path = address[strings.Index(address, "@")+1:at], address[at+1:]
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	owner, name, ok := strings.Cut(path, "/")
	if !ok || !nameForm.MatchString(owner) || !regexp.MustCompile(`^[\w.-]+$`).MatchString(name) || !nameForm.MatchString(host) {
		return "", errors.New("this only works for a repository on GitHub. For others, give the person the link that the push gave")
	}
	return host + "/" + owner + "/" + name, nil
}

// ---- Running git

func (r *Remotes) path(f folder) string {
	return filepath.Join(r.own, fmt.Sprintf("repository-%d", slices.IndexFunc(r.folders, func(o folder) bool { return o.path == f.path })))
}

// repository is the own one for a folder. It stays until the agent ends, so that the next push is quick.
func (r *Remotes) repository(ctx context.Context, f folder) (string, error) {
	path := r.path(f)
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	_, err := r.git(ctx, "", "init", "--quiet", "--bare", "--template=", "--object-format="+f.format, path)
	return path, err
}

// take gets commits from the folder, through a copy of its repository.
func (r *Remotes) take(ctx context.Context, repository string, f folder, refs ...string) (string, error) {
	args := []string{"fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", "--update-shallow"}
	if refs[0] == "--prune" {
		args, refs = append(args, "--prune"), refs[1:]
	}
	from, err := r.copied(ctx, f)
	if err != nil {
		return "", err
	}
	return r.out(ctx, repository, "file", append(append(args, "--", from), refs...)...)
}

func (r *Remotes) git(ctx context.Context, repository string, args ...string) (string, error) {
	return r.out(ctx, repository, "none", args...)
}

// out runs git in the own folder, or in the own repository. Only the named protocols can be used.
func (r *Remotes) out(ctx context.Context, repository, protocols string, args ...string) (string, error) {
	program := find("git")
	if program == "" {
		return "", errors.New("git isn't installed on this computer")
	}
	safe := []string{"-c", "core.hooksPath=" + filepath.Join(r.own, "no-hooks"), "-c", "core.fsmonitor=false", "-c", "maintenance.auto=false", "-c", "gc.auto=0"}
	if repository != "" {
		safe = append(safe, "--git-dir="+repository)
	}
	return r.run(ctx, program, append(safe, args...), "GIT_ALLOW_PROTOCOL="+protocols, "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "GIT_CEILING_DIRECTORIES="+r.own)
}

func (r *Remotes) hub(ctx context.Context, args ...string) (string, error) {
	return r.run(ctx, find("gh"), args, "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1")
}

func (r *Remotes) run(ctx context.Context, program string, args []string, env ...string) (string, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = r.own
	// Nobody could answer a question about a password
	cmd.Env = append(Environment(), append(env, "SSH_ASKPASS_REQUIRE=never", "LC_ALL=C")...)
	apart(cmd)
	cmd.WaitDelay = 2 * time.Second // ssh can go on to use its connection again (ControlPersist), and still has the pipe then
	var out, said bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &said
	if err := cmd.Run(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		why := strings.TrimSpace(said.String())
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New(cmp.Or(shown(why), err.Error()))
	}
	if slices.Contains(args, "push") { // The remote can say something, such as where to make a pull request
		return shown(strings.TrimSpace(said.String())), nil
	}
	return out.String(), nil
}

// Environment is that of the person, without what an agent or git around Ground Control left in it.
func Environment() []string {
	return slices.DeleteFunc(os.Environ(), func(e string) bool {
		name, _, _ := strings.Cut(e, "=")
		if slices.Contains([]string{"GIT_SSH", "GIT_SSH_COMMAND", "GIT_ASKPASS"}, name) {
			return false
		}
		return slices.ContainsFunc([]string{"GIT_", "CLAUDE", "ANTHROPIC", "AI_AGENT", "MCP_", "GROUND_CONTROL_", "BASH_ENV"}, func(p string) bool {
			return strings.HasPrefix(name, p)
		})
	})
}

func find(program string) string {
	p, _ := exec.LookPath(program)
	return p
}

// quoted writes a command as someone would type it.
func quoted(args []string) string {
	all := make([]string, len(args))
	for i, a := range args {
		q, err := syntax.Quote(a, syntax.LangBash)
		if err != nil {
			q = fmt.Sprintf("%q", a)
		}
		all[i] = q
	}
	return strings.Join(all, " ")
}

// Put copies the files of Done into a new folder below `into`, which an agent can write to. It can't be led elsewhere by a link there.
func (d Done) Put(into, name string) error {
	root, err := os.OpenRoot(into)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Mkdir(name, 0o700); err != nil {
		return err
	}
	for to, from := range d.Files {
		if err := put(root, filepath.Join(name, to), from); err != nil {
			return err
		}
	}
	return nil
}

func put(root *os.Root, to, from string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := root.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}
