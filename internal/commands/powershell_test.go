package commands

import (
	"encoding/base64"
	"encoding/binary"
	"testing"
	"unicode/utf16"
)

func encoded(text string) string {
	data := []byte{}
	for _, c := range utf16.Encode([]rune(text)) {
		data = binary.LittleEndian.AppendUint16(data, c)
	}
	return base64.StdEncoding.EncodeToString(data)
}

func TestLookPowerShell(t *testing.T) {
	for command, want := range map[string]string{
		"git push":                  "push",
		"git push origin HEAD:main": "push",
		"git.exe push":              "push",
		"GIT.EXE push":              "push",
		"& git push":                "push",
		`& "git" push`:              "push",
		`& "C:\Program Files\Git\cmd\git.exe" push origin main`: "push",
		`& 'C:\Program Files\Git\cmd\git.exe' push`:             "push",
		`& "$env:ProgramFiles\Git\cmd\git.exe" push`:            "push",
		`& ${env:ProgramFiles}\Git\cmd\git.exe push`:            "push",
		"g`it pu`sh":                                  "push",
		"git `\n  push":                               "push",
		"git pu`sh origin main":                       "push",
		`git "push"`:                                  "push",
		"git ‘push’":                                  "push",
		"git status; git push":                        "push read",
		"git status\r\ngit push":                      "push read",
		"git add . && git push":                       "push work",
		"git fetch || git push":                       "push read",
		"if ($?) { git push }":                        "push",
		"if ($LASTEXITCODE -eq 0) {git push}":         "push",
		"foreach ($b in $all) { git push origin $b }": "push",
		"try { git push } catch { Write-Host no }":    "push other",
		"$out = git push 2>&1":                        "push",
		"$out=git push":                               "push",
		"[string] $out = git push":                    "push",
		"$x = @{a = git push}":                        "push",
		"(git push)":                                  "push",
		"$(git push)":                                 "push",
		`Write-Output "x $(git push) y"`:              "push other",
		"@\"\n$(git push)\n\"@":                       "push",
		"git --% push origin main":                    "push",
		"git -c alias.x=push x":                       "push other",
		"Invoke-Expression 'git push'":                "push other",
		`iex "git push"`:                              "push other",
		"Invoke-Command -ScriptBlock { git push }":    "push other",
		"Start-Process git -ArgumentList 'push','origin','main'":                                   "push other",
		"Start-Process git 'push origin main' -NoNewWindow -Wait":                                  "push other",
		`Start-Process -FilePath "git" -ArgumentList "push origin main" -WorkingDirectory C:\shop`: "push other",
		"Start-Process git -WorkingDirectory C:\\shop -ArgumentList push":                          "push other",
		"saps git push":                                     "push other",
		`cmd /c "git push"`:                                 "push other",
		"cmd.exe /d /s /c git push":                         "push other",
		`cmd /c "cd x && git push"`:                         "push read other",
		`cmd /c "g^it pu^sh"`:                               "push other",
		`cmd /c start "" git push`:                          "push other",
		`powershell -Command "git push"`:                    "push other",
		`pwsh -NoProfile -c "git push"`:                     "push other",
		"pwsh -ExecutionPolicy Bypass -Command git push":    "push other",
		"powershell -EncodedCommand " + encoded("git push"): "push other",
		"pwsh -e " + encoded("npm publish"):                 "deploy other",
		"wsl git push":                                      "push other",
		"gh pr create --title x":                            "pr",
		"gh.exe pr merge 3 --squash":                        "merge",
		`& "C:\Program Files\GitHub CLI\gh.exe" pr merge 3`: "merge",
		"gh workflow run release.yml":                       "deploy other",

		"npm run deploy":                          "deploy other",
		"npm.cmd run deploy":                      "deploy other",
		"npx.cmd cdk deploy":                      "deploy other",
		"NPM publish":                             "deploy other",
		`.\deploy.ps1`:                            "deploy other",
		`& .\scripts\deploy.ps1`:                  "deploy other",
		`. .\deploy.ps1`:                          "deploy other",
		`pwsh -File deploy.ps1`:                   "deploy other",
		"$env:AWS_PROFILE = 'x'; terraform apply": "deploy other",
		"Publish-Module -Name x":                  "deploy other",
		"Publish-AzWebApp":                        "deploy other",
		"New-AzResourceGroupDeployment -Name x":   "deploy other",
		"kubectl apply -f x.yaml":                 "deploy other",
		"aws s3 sync dist s3://shop":              "deploy other",
		"vercel --prod":                           "deploy other",

		// What only looks like one
		"git commit -m \"Fix deploy and git push\"":         "commit",
		"git commit -m \"say `\"git push`\" later\"":        "commit",
		"git commit -m @'\nDon't git push\nnpm publish\n'@": "commit",
		"git commit -m 'it''s; git push'":                   "commit",
		"# git push":                                        "",
		"<# git push #> git status":                         "read",
		"git status # then git push":                        "read",
		"echo git push":                                     "read",
		"echo 'a; git push'":                                "read",
		"cat deploy.ps1":                                    "read",
		"git log --oneline":                                 "read",
		"git log 2>&1":                                      "read",
		"git log 2>$null":                                   "read",
		"git log > log.txt":                                 "read other",
		"git log $x":                                        "other",
		"echo x >> notes.txt":                               "read other",
		"Get-Content x":                                     "other",
		"npm test":                                          "other",
		"$x = 'git push'":                                   "",
		"$env:CI = 'true'":                                  "other",
		"$x.Delete()":                                       "other",
		"[IO.File]::Delete('a')":                            "other",
		"& $tool push":                                      "other",
	} {
		if got := LookPowerShell(command).String(); got != want {
			t.Errorf("%q is %q, and not %q", command, got, want)
		}
	}
}

// Git Bash runs these on Windows too.
func TestLookFromBashOnWindows(t *testing.T) {
	for command, want := range map[string]string{
		`cmd //c "git push"`:                      "push other",
		`cmd.exe /c git push`:                     "push other",
		`powershell.exe -Command "git push"`:      "push other",
		`pwsh -c 'npm publish'`:                   "deploy other",
		`"C:\Program Files\Git\cmd\git.exe" push`: "push",
		"npm.cmd publish":                         "deploy other",
		"winpty git push":                         "push other",
	} {
		if got := Look(command).String(); got != want {
			t.Errorf("%q is %q, and not %q", command, got, want)
		}
	}
}

// Nothing of any of these may make it stop or panic.
func FuzzLookPowerShell(f *testing.F) {
	for _, s := range []string{"git push", "'", `"$(`, "@'\n", "@\"\n$(\n\"@", "`", "<#", "${", "> ", "& ", "$x +=", "cmd /c", "pwsh -e", "start", "$(\")"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) { LookEither(text) })
}
