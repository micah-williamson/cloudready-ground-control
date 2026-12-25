// Package remote pushes, fetches, and makes pull requests for an agent, with the login of the person. The sandbox hides that login from the agent.
//
// All of it runs outside of the sandbox, so nothing that an agent wrote may have a say in it. A repository can name programs that git then starts. So
// git never runs in the folder of the agent here. It works in a repository of its own, and only takes commits from a copy of the one in the folder, see
// copy.go.
//
// The addresses are those that were in the folder before the agent started, and a repository that it makes itself can't be pushed. For the next agent
// that one was there before, so an agent can still leave a repository with an address of its choice for a later one.
//
// Without the sandbox, an agent of the person works in all of their repositories, see Everywhere. What is given up then is where an address comes from: it can
// be from the agent. Nothing would be won by refusing that, because commands without a sandbox can open the login by themselves. All else stays: git doesn't run
// in the repository, so its hooks, programs and links count for nothing, the address has to lead to another computer, and each push has its permission. The question
// about it names the address, and an answer only counts for that one.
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

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
)

// Remotes are those of the repositories in the folder of one agent.
type Remotes struct {
	own          string // a folder that the agent can't open
	found        repositories.Found
	repositories []*repository
	inFolder     int // how many of them Look was given. They are the first
	everywhere   bool
	closed       string     // the folder that Everywhere leaves out
	numbers      sync.Mutex // for the repositories, which Everywhere adds to
	mu           sync.Mutex // one at a time: they share the folder
}

type repository struct {
	number int
	path   string // the folder that belongs to it, or the first worktree when it is elsewhere
	// broken is why it can't be used. Only who wants to use this one is told.
	broken error
	// odd says that it names a program for fetching. No git that is up to date runs it here, but there are older ones.
	odd     bool
	remotes map[string]addresses
	// Where it is, which one that is, and how it names objects.
	git    string
	is     os.FileInfo
	format string
}

type addresses struct{ push, fetch string }

// Action is something that was checked, and not done yet.
type Action struct {
	// Permission is the one that counts for it, and Exact is what will run.
	Permission protocol.Asked
	Exact      string
	Folder     string // of the repository
	Do         func(context.Context) (Done, error)
}

// Done is what the agent hears.
type Done struct {
	Text string
	// Folder is where it was done.
	Folder string
	// Then is a command that the agent has to run in its folder, because nobody else runs git there. It is for bash.
	Then string
	// PowerShell is the same command for PowerShell, where Then isn't one of that too.
	PowerShell string
	// Files are for that command, and have to be put where it finds them. The command has "{}/" and the name for each of them.
	Files map[string]string
}

const (
	atOnce = 8 // repositories that are looked at
	// longest is how long that can take for one. An agent can have made it, with settings that lead to something that never ends.
	longest       = 10 * time.Second
	largestConfig = 1 << 20
)

// Look finds the remotes of the repositories, before the agent starts. `own` is an empty folder. What is wrong with one of them doesn't stop the others.
func Look(ctx context.Context, own string, found repositories.Found) (*Remotes, error) {
	r := &Remotes{own: own, found: found}
	known := map[string]*repository{}
	for _, p := range found.Places {
		if p.Broken != nil || p.Common == "" {
			continue // found.Of says so
		}
		one := known[p.Common]
		if one == nil { // its worktrees have the same remotes
			one = &repository{number: len(r.repositories), path: p.Path, git: p.Common, remotes: map[string]addresses{}}
			known[p.Common] = one
			r.repositories = append(r.repositories, one)
		}
		if !p.Worktree {
			one.path = p.Path
		}
	}
	var looking sync.WaitGroup
	places := make(chan struct{}, atOnce)
	for _, one := range r.repositories {
		places <- struct{}{}
		looking.Go(func() {
			defer func() { <-places }()
			one.broken = r.look(ctx, one)
		})
	}
	looking.Wait()
	r.inFolder = len(r.repositories)
	return r, ctx.Err()
}

// Everywhere is for an agent of the person without the sandbox. It adds all repositories of the person on this computer, wherever they are, and those that are
// made while the agent runs, but none in the folder `closed`. They aren't searched for: each is looked at when the agent names it.
//
// What was there before the agent started doesn't count then, also not in its folder. Outpost can't know that about a repository that it sees for the first
// time, and an agent that can change all files can make an old one look like it. So the address is the one of this moment. The person is asked about exactly
// that one, and when it is another one by the time of the push, nothing is pushed.
func (r *Remotes) Everywhere(closed string) {
	if real, err := filepath.EvalSymlinks(closed); err == nil {
		closed = real
	}
	r.everywhere, r.closed = true, closed
}

// look reads the settings of one repository.
func (r *Remotes) look(ctx context.Context, one *repository) error {
	ctx, done := context.WithTimeout(ctx, longest)
	defer done()
	err := r.read(ctx, one)
	if ctx.Err() != nil {
		return fmt.Errorf("looking at the settings of %s took too long", one.git)
	}
	return err
}

func (r *Remotes) read(ctx context.Context, one *repository) (err error) {
	if find("git") == "" {
		return errors.New("git isn't installed on this computer")
	}
	if one.is, err = os.Lstat(one.git); err != nil {
		return err
	}
	if !one.is.IsDir() {
		return fmt.Errorf("%s isn't a folder", one.git)
	}
	config := filepath.Join(one.git, "config")
	if info, err := os.Stat(config); err != nil || !info.Mode().IsRegular() || info.Size() > largestConfig {
		return fmt.Errorf("%s has no settings that git wrote", one.git)
	}
	// An agent can have made this repository before, and a link can lead to a file of the person that it can't open
	if to, err := filepath.EvalSymlinks(config); err != nil || !within(to, one.git) && !within(to, r.found.Folder) {
		return fmt.Errorf("the settings of %s are elsewhere", one.git)
	}
	// Only this one file, and no others that it names
	out, err := r.git(ctx, "", "config", "--file", config, "--no-includes", "--null", "--list")
	if err != nil {
		return fmt.Errorf("git can't read the settings of %s", one.git)
	}
	more := false
	one.format = "sha1"
	for entry := range strings.SplitSeq(out, "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		more = more || strings.HasPrefix(key, "include")
		if key == "extensions.objectformat" {
			one.format = formatOf(value)
		}
		one.odd = one.odd || oddForm.MatchString(key)
		rest, is := strings.CutPrefix(key, "remote.")
		name, pushes := strings.CutSuffix(rest, ".pushurl")
		if !pushes {
			var fetches bool
			name, fetches = strings.CutSuffix(rest, ".url")
			is = is && fetches
		}
		// The agent gets a command with this name in it
		if !is || value == "" || !branchFits(name) {
			continue
		}
		a := one.remotes[name]
		if pushes { // the first of several counts
			a.push = cmp.Or(a.push, value)
		} else {
			a.fetch = cmp.Or(a.fetch, value)
		}
		one.remotes[name] = a
	}
	for _, file := range []string{"config", "config.worktree"} {
		if file == "config" && !more || !regular(filepath.Join(one.git, file)) {
			continue
		}
		out, _ := r.git(ctx, "", "config", "--file", filepath.Join(one.git, file), "--includes", "--name-only", "--get-regexp", oddForm.String())
		one.odd = one.odd || out != ""
	}
	return nil
}

func within(path, folder string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(rel)
}

// Broken says which repositories can't be used, and why.
func (r *Remotes) Broken() (why []error) {
	for _, p := range r.found.Places {
		if p.Broken != nil {
			why = append(why, fmt.Errorf("%s: %w", p.Path, p.Broken))
		}
	}
	for _, one := range r.repositories {
		if one.broken != nil {
			why = append(why, one.broken)
		}
	}
	return why
}

// WithLogin gives the names of remotes that have a login in their address. Every command of an agent can read and use it.
func (r *Remotes) WithLogin() (names []string) {
	for _, f := range r.repositories {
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
	oddForm    = regexp.MustCompile(`^remote\..*\.(uploadpack|vcs)$`)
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

// repository gives the one that a folder is in. Without a folder, it is the only one that there is. Whatever an agent does to the folders meanwhile, this
// can only give one that was there before it started, but with Everywhere.
func (r *Remotes) repository(ctx context.Context, path string) (*repository, error) {
	if path == "" {
		if r.inFolder == 1 {
			if r.everywhere {
				return r.now(ctx, r.repositories[0].path)
			}
			return r.repositories[0], r.repositories[0].broken
		}
		path = r.found.Folder
		if !slices.ContainsFunc(r.found.Places, func(p repositories.Place) bool { return p.Path == path }) {
			return nil, errors.New("say which repository this is about, with the full path of a folder in it")
		}
	}
	if !filepath.IsAbs(path) {
		return nil, errors.New("give the folder as a full path")
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, errors.New("this folder isn't there")
	}
	if r.everywhere {
		return r.now(ctx, path)
	}
	if !within(path, r.found.Folder) {
		return nil, fmt.Errorf("this is outside of your folder, %s", r.found.Folder)
	}
	if place, err := r.found.Of(path); err == nil && place.Broken == nil {
		// Which one it is counts, and not what it is called
		is, err := os.Stat(place.Common)
		if err != nil {
			return nil, err
		}
		for _, one := range r.repositories {
			if one.is != nil && os.SameFile(is, one.is) || one.is == nil && one.git == place.Common {
				return one, one.broken
			}
		}
	}
	for at := path; within(at, r.found.Folder); at = filepath.Dir(at) {
		if _, err := os.Lstat(filepath.Join(at, ".git")); err != nil {
			continue
		}
		for _, p := range r.found.Places {
			if p.Path == at && p.Broken != nil {
				return nil, fmt.Errorf("the repository in %s can't be used: %w", at, p.Broken)
			}
		}
		return nil, fmt.Errorf("the repository in %s wasn't there when you started, such as one that you cloned. Outpost doesn't use the login of the person for it, "+
			"because its addresses can come from you. Tell the person: they can push it themselves, and an agent of a new chat can too", at)
	}
	return nil, fmt.Errorf("%s isn't in a repository", path)
}

// now gives a repository as it is at this moment, for Everywhere. Nothing of an earlier look counts: an agent can move a repository, delete it, and clone another
// one to the same place, which can even get the same number from the file system. So what is pushed always goes to the address that belongs to it now.
//
// It has to be the person's own. git doesn't work in one of another user of the computer either, because its settings are from them.
func (r *Remotes) now(ctx context.Context, path string) (*repository, error) {
	at := path
	for {
		if _, err := os.Lstat(filepath.Join(at, ".git")); err == nil {
			break
		}
		if filepath.Dir(at) == at {
			return nil, fmt.Errorf("%s isn't in a repository", path)
		}
		at = filepath.Dir(at)
	}
	place, err := repositories.At(at)
	if err != nil {
		return nil, fmt.Errorf("the repository in %s can't be used: %w", at, err)
	}
	if repositories.In(place.Path, r.closed) || repositories.In(place.Common, r.closed) {
		return nil, errors.New("the settings of Outpost are closed for agents")
	}
	if !mine(place.Common) || !mine(filepath.Join(place.Common, "config")) {
		return nil, fmt.Errorf("the repository in %s belongs to another user of this computer, so Outpost doesn't use the login of the person for it", at)
	}
	one := &repository{path: place.Path, git: place.Common, remotes: map[string]addresses{}}
	if place.Worktree {
		if main, err := repositories.At(filepath.Dir(place.Common)); err == nil && main.Common == place.Common {
			one.path = main.Path
		}
	}
	if err := r.look(ctx, one); err != nil {
		return nil, err
	}
	// Only the number is taken over, for the copy that was made of it, so that the next push is quick. The copy is brought up to date each time
	r.numbers.Lock()
	defer r.numbers.Unlock()
	for _, known := range r.repositories {
		if known.git == one.git && known.is != nil && os.SameFile(known.is, one.is) && known.format == one.format {
			one.number = known.number
			return one, nil
		}
	}
	one.number = len(r.repositories)
	r.repositories = append(r.repositories, one)
	return one, nil
}

// mine is for tests, which can't make something that belongs to someone else.
var mine = repositories.Mine

func (r *Remotes) find(ctx context.Context, path, name string) (*repository, addresses, error) {
	f, err := r.repository(ctx, path)
	if err != nil {
		return nil, addresses{}, err
	}
	if f.odd {
		return f, addresses{}, fmt.Errorf("the settings of git in %s have a program for a remote (uploadpack or vcs). Outpost doesn't push from such a folder", f.path)
	}
	a, ok := f.remotes[name]
	if !ok && r.everywhere {
		return f, a, fmt.Errorf("%s has no remote with this name", f.path)
	}
	if !ok {
		return f, a, fmt.Errorf("%s had no remote with this name when you started. One that was added later doesn't count", f.path)
	}
	a.push = cmp.Or(a.push, a.fetch)
	a.fetch = cmp.Or(a.fetch, a.push)
	if !away(a.push) || !away(a.fetch) {
		return f, a, errors.New("Outpost only works with remotes that have an https, http or ssh address")
	}
	return f, a, nil
}

// Push checks a push of one branch. main, master and the default branch of the remote have a permission of their own.
func (r *Remotes) Push(ctx context.Context, path, name, branch string, replace bool) (*Action, error) {
	f, a, err := r.find(ctx, path, name)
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
	action := &Action{Permission: protocol.AskedPullRequest, Folder: f.path}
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
		repository, err := r.ownFor(ctx, f)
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
			Text:   strings.TrimSpace(fmt.Sprintf("Pushed %s to %s (%s), at %.12s.\n%s", branch, name, shown(a.push), commit, said)),
			Folder: cmp.Or(path, f.path),
			Then:   fmt.Sprintf("git update-ref refs/remotes/%s/%s %s", name, branch, commit),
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
	f, a, err := r.find(ctx, path, name)
	if err != nil {
		return Done{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	repository, err := r.ownFor(ctx, f)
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
		return Done{Folder: cmp.Or(path, f.path), Text: fmt.Sprintf("Nothing is new on %s, which has %d branches.", name, count)}, nil
	}
	slices.Sort(updates)
	refs := r.path(f) + ".refs"
	if err := os.WriteFile(refs, []byte(strings.Join(updates, "")), 0o600); err != nil {
		return Done{}, err
	}
	done := Done{
		Folder: cmp.Or(path, f.path),
		Text:   fmt.Sprintf("Fetched %s: %d branches and tags are new or different.", name, len(updates)),
		Then:   "git update-ref --stdin < {}/refs",
		Files:  map[string]string{"refs": refs},
	}
	// PowerShell can't give a file to a program as it is: it puts line ends of Windows on each line, which git takes for a part of the name
	done.PowerShell = "Get-Content -LiteralPath {}/refs | ForEach-Object { $one = $_ -split ' '; git update-ref $one[1] $one[2] }"
	bundle := r.path(f) + ".bundle"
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
func (r *Remotes) PullRequest(ctx context.Context, path, name, branch, base, title, body string, draft bool) (*Action, error) {
	f, a, err := r.find(ctx, path, name)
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
	return &Action{Permission: protocol.AskedPullRequest, Folder: f.path, Exact: quoted(append([]string{"gh"}, args...)), Do: func(ctx context.Context) (Done, error) {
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
func (r *Remotes) Merge(ctx context.Context, path, name string, number int, how string) (*Action, error) {
	f, a, err := r.find(ctx, path, name)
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
	return &Action{Permission: protocol.AskedPushMain, Folder: f.path, Exact: quoted(append([]string{"gh"}, args...)), Do: func(ctx context.Context) (Done, error) {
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

func (r *Remotes) path(f *repository) string {
	return filepath.Join(r.own, fmt.Sprintf("repository-%d", f.number))
}

// ownFor is the own repository for one of the folder. It stays until the agent ends, so that the next push is quick.
func (r *Remotes) ownFor(ctx context.Context, f *repository) (string, error) {
	path := r.path(f)
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	_, err := r.git(ctx, "", "init", "--quiet", "--bare", "--template=", "--object-format="+f.format, path)
	return path, err
}

// take gets commits from the folder, through a copy of its repository.
func (r *Remotes) take(ctx context.Context, repository string, f *repository, refs ...string) (string, error) {
	args := []string{"fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", "--update-shallow"}
	if refs[0] == "--prune" {
		args, refs = append(args, "--prune"), refs[1:]
	}
	from, err := r.copied(ctx, f)
	if err != nil {
		return "", err
	}
	said, err := r.out(ctx, repository, "file", append(append(args, "--", from), refs...)...)
	if err != nil {
		if _, is := os.Lstat(filepath.Join(f.git, "objects", "info", "alternates")); is == nil {
			err = fmt.Errorf("%w. This repository has only a part of its commits, and the rest is in another one, such as after git clone --shared. Outpost only takes what is "+
				"really in it. `git repack -a -d` and then deleting .git/objects/info/alternates gives it all of them", err)
		}
	}
	return said, err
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

// Environment is that of the person, without what an agent or git around Outpost left in it.
func Environment() []string {
	return slices.DeleteFunc(os.Environ(), func(e string) bool {
		name, _, _ := strings.Cut(e, "=")
		if slices.Contains([]string{"GIT_SSH", "GIT_SSH_COMMAND", "GIT_ASKPASS"}, name) {
			return false
		}
		return slices.ContainsFunc([]string{"GIT_", "CLAUDE", "ANTHROPIC", "AI_AGENT", "MCP_", "OUTPOST_", "BASH_ENV"}, func(p string) bool {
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
