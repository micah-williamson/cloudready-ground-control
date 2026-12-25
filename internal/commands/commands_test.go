package commands

import (
	"slices"
	"strings"
	"testing"
)

func (f Found) String() string {
	var s []string
	for _, w := range []struct {
		name string
		is   bool
	}{{"push", f.Push}, {"pr", f.PullRequest}, {"merge", f.Merge}, {"deploy", f.Deploy}, {"commit", f.Commit}, {"work", f.Work}, {"read", f.Read}, {"other", f.Other}} {
		if w.is {
			s = append(s, w.name)
		}
	}
	return strings.Join(s, " ")
}

func TestLook(t *testing.T) {
	for command, want := range map[string]string{
		// Pushes, also those that a rule with words would miss
		"git push":                                    "push",
		"git push origin HEAD":                        "push",
		"git -C . push origin main":                   "push other",
		"git -C ~/dev/push-to-talk status":            "read other",
		"git -C ~/dev/push-to-talk push":              "push other",
		"git --git-dir ~/push/.git push":              "push other",
		"timeout 20 git push origin main":             "push other",
		"nohup git push &":                            "push other",
		"env -u X git push origin main":               "push other",
		"sudo -u sam git push":                        "push other",
		"sh -c 'git push origin main'":                "push other",
		`bash -lc "cd x && git push"`:                 "push read other",
		"eval git push":                               "push other",
		`eval "git push"`:                             "push other",
		`git "push" origin main`:                      "push",
		`g\it pu\sh`:                                  "push",
		"/usr/bin/git push":                           "push",
		"{git,push,origin,main}":                      "push",
		"echo $(git push)":                            "push read",
		"git -c alias.x=push x":                       "push other",
		"echo main | xargs git push origin":           "push read other",
		"git push origin a; git push origin main":     "push",
		"if true; then git push; fi":                  "push read",
		"cat <<EOF\ngit push\nEOF":                    "read",
		`git commit -m "Fix deploy and git push"`:     "commit",
		"echo git push":                               "read",
		"grep -r 'npm publish' .":                     "read",
		"gh pr create --title x":                      "pr",
		"gh pr merge 3 --squash":                      "merge",
		"gh api -X PUT repos/a/b/pulls/3/merge":       "merge",
		"gh pr list":                                  "other",
		"gh workflow run release.yml":                 "deploy other",
		"npm run deploy":                              "deploy other",
		"npm run build && npm run deploy -- --name x": "deploy other",
		"npm run deploy:prod":                         "deploy other",
		"yarn deploy":                                 "deploy other",
		"npm publish":                                 "deploy other",
		"./deploy.sh":                                 "deploy other",
		"bash scripts/deploy-prod.sh":                 "deploy other",
		"node scripts/deploy.mjs prod":                "deploy other",
		"npx cdk deploy --all":                        "deploy other",
		"pnpm dlx wrangler deploy":                    "deploy other",
		"npm exec -- cdk deploy":                      "deploy other",
		"kubectl -n shop apply -f x.yaml":             "deploy other",
		"kubectl get pods":                            "other",
		"terraform plan":                              "other",
		"AWS_PROFILE=x terraform apply":               "deploy other",
		"aws s3 sync dist s3://shop":                  "deploy other",
		"aws s3 ls":                                   "other",
		"aws lambda update-function-code --zip x":     "deploy other",
		"aws sts get-caller-identity":                 "other",
		"vercel":                                      "deploy other",
		"vercel dev":                                  "other",
		"make deploy":                                 "deploy other",
		"make":                                        "other",
		"node test/deploy.test.mjs":                   "other",
		"cat deploy.sh":                               "read",
		"mkdir deploy":                                "other",
		"timeout 5 cat deploy.sh":                     "read other",
		"npm test":                                    "other",
		// An image that goes to a registry, with whatever is before that word
		"docker push x/y:1":                                           "deploy other",
		"/usr/bin/docker push x/y":                                    "deploy other",
		"docker --config /tmp/c push x/y":                             "deploy other",
		"docker -l debug image push x/y":                              "deploy other",
		"docker login -u a --password-stdin r < p && docker push r/x": "deploy other",
		"sh -c 'docker push x/y'":                                     "deploy other",
		"docker build -t x/y --push .":                                "deploy other",
		"docker build -t x/y --push=false .":                          "other",
		"docker buildx build --platform linux/arm64 --push .":         "deploy other",
		"docker build -o type=registry .":                             "deploy other",
		"docker build --output=type=image,push=true .":                "deploy other",
		"docker build -otype=registry .":                              "deploy other",
		"docker build --cache-to type=registry,ref=x/y .":             "deploy other",
		"docker build -o out .":                                       "other",
		"docker buildx imagetools create -t x/y:2 x/y:1":              "deploy other",
		"docker buildx imagetools inspect x/y":                        "other",
		"docker compose push":                                         "deploy other",
		"docker manifest push x/y":                                    "deploy other",
		"docker build -t x .":                                         "other",
		"docker run --rm x npm test":                                  "other",
		"docker login -u a --password-stdin r":                        "other",
		"podman push x/y":                                             "deploy other",
		"buildah push x/y":                                            "deploy other",
		"skopeo copy docker-archive:x docker://y":                     "deploy other",
		"crane push x.tar x/y":                                        "deploy other",
		"npx cdk publish-assets Shop":                                 "deploy other",
		"npx cdk-assets -p cdk.out/Shop.assets.json publish":          "deploy other",
		"npx cdk synth":                                               "other",
		// What looks like reading, and can run something
		"git fetch --upload-pa='touch x' .":   "other",
		"git grep --op=./x.sh a":              "other",
		"git log --outp=file":                 "other",
		"git log --oneline --exclude=x --all": "read",
		"[[ 'a[$(touch x)]' -eq 0 ]]":         "other",
		"test -v 'a[$(touch x)]'":             "other",
		"test -f package.json":                "read",
		"x='a[$(touch x)]'; echo $((x))":      "read other",
		"x='$(touch x)'; echo ${x@P}":         "read other",
		"PATH=./x; ls":                        "read other",
		"export PATH=./x; ls":                 "read other",
		"npm run employees":                   "other",
		"git add . && git commit -m x":        "commit work",
		"git switch -c feature":               "commit",
		"git switch main":                     "work",
		"git checkout -b x":                   "commit",
		"git branch":                          "read",
		"git branch x":                        "commit",
		"git status --short":                  "read",
		"git log --oneline | head -3":         "read",
		"git log --output=x":                  "other",
		"git diff --ext-diff":                 "other",
		"git -c core.fsmonitor=./x status":    "read other",
		"git rebase --exec ./x main":          "commit other",
		"git stash":                           "work",
		"git stash list":                      "read",
		"git remote -v":                       "read",
		"git remote add x y":                  "other",
		"git grep -O./x y":                    "other",
		"ls -la > x":                          "read other",
		"ls 2>/dev/null":                      "read",
		"cat x 2>&1":                          "read",
		"./ls":                                "other",
		"PATH=. ls":                           "read other",
		"ls() { ./x; }; ls":                   "read other",
		"$x push":                             "other",
		"":                                    "",
		"Get-ChildItem | Where-Object { $_.Length -gt 1": "other",
		"if ($x) { git push origin main":                 "push other",
		"if ($x) { npm run deploy":                       "deploy other",
	} {
		if got := Look(command).String(); got != want {
			t.Errorf("%q is %q, and not %q", command, got, want)
		}
	}
	if got := Look(strings.Repeat("eval ", 100) + "git push"); !got.Other {
		t.Error(got)
	}
}

// What the person is told set it off is always a piece of the command.
func TestWhatSetItOff(t *testing.T) {
	for command, want := range map[string]struct{ deploys, commits []string }{
		"npm publish --registry http://localhost:4873": {deploys: []string{"npm publish"}},
		"./deploy-prod.sh":                                {deploys: []string{"./deploy-prod.sh"}},
		"bash scripts/deploy-prod.sh --now":               {deploys: []string{"scripts/deploy-prod.sh"}},
		`git commit -am "New prices" && ./deploy-prod.sh`: {deploys: []string{"./deploy-prod.sh"}, commits: []string{"git commit"}},
		"npm run build && npm run deploy -- --name x":     {deploys: []string{"npm run deploy"}},
		"kubectl -n shop apply -f x.yaml":                 {deploys: []string{"kubectl -n shop apply"}},
		"npx cdk deploy":                                  {deploys: []string{"cdk deploy"}},
		"make build deploy":                               {deploys: []string{"make build deploy"}},
		"aws s3 sync dist s3://shop":                      {deploys: []string{"aws s3 sync"}},
		"sh -c 'npm publish'":                             {deploys: []string{"npm publish"}},
		"echo npm publish; npm publish":                   {deploys: []string{"npm publish"}},
		"gh workflow run release.yml":                     {deploys: []string{"gh workflow run"}},
		"git switch -c fix":                               {commits: []string{"git switch"}},
		// Not written so in the command, so nothing is said
		`sh -c "npm \"publish\""`: {},
		`npm pub\lish`:            {},
		`npm "publish"`:           {},
		"ls":                      {},
		"make test":               {},
	} {
		f := Look(command)
		if !slices.Equal(f.Deploys, want.deploys) || !slices.Equal(f.Commits, want.commits) {
			t.Errorf("%s: %q and %q", command, f.Deploys, f.Commits)
		}
		for _, part := range append(f.Deploys, f.Commits...) {
			if !strings.Contains(command, part) {
				t.Errorf("%s: %q isn't in it", command, part)
			}
		}
	}
	for command, want := range map[string]string{"npm publish --tag next": "npm publish", `& .\deploy.ps1`: `.\deploy.ps1`, "pwsh -File deploy.ps1": "deploy.ps1"} {
		if got := LookPowerShell(command).Deploys; !slices.Equal(got, []string{want}) {
			t.Errorf("%s: %q", command, got)
		}
	}
	long := "./deploy-" + strings.Repeat("x", 100) + ".sh"
	if f := Look(long); !f.Deploy || len(f.Deploys) != 0 {
		t.Errorf("got %q", f.Deploys)
	}
}
