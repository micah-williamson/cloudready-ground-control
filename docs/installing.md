# Installing Ground Control

Each release has one program for each system. The steps below download it, check it and put it in place. They work for a person and for a coding agent: run the commands of your system together, and stop if one fails.

For what Ground Control needs besides, such as Claude Code, see the [requirements](../README.md#requirements).

## Before you start

The check uses the [GitHub CLI](https://cli.github.com), `gh`, in a current version. It needs no account and no login for this, only a connection, because `gh` fetches the keys that it checks with.

It checks two things:

- **The checksum** shows that the file arrived complete. It is published next to the file, so it doesn't show who made it.
- **The attestation** is a statement, signed with a certificate that GitHub Actions got for that run, that the release workflow of this repository built exactly this file from the tag of the release.

Neither shows that the program is free of faults. The source is all in this repository.

## Linux

```sh
repo=oknormal/cloudready-ground-control
case $(uname -m) in x86_64) arch=amd64 ;; aarch64 | arm64) arch=arm64 ;; esac
file=ground-control-linux-$arch
tag=$(curl -sSfLo /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest") && tag=${tag##*/}
url=https://github.com/$repo/releases/download/$tag

cd "$(mktemp -d)" &&
curl -sSfLO "$url/$file" -O "$url/SHA256SUMS" -O "$url/attestations.jsonl" &&
grep " $file\$" SHA256SUMS | sha256sum -c - &&
gh attestation verify "$file" --repo "$repo" --bundle attestations.jsonl \
  --signer-workflow "$repo/.github/workflows/release.yml" --source-ref "refs/tags/$tag" --deny-self-hosted-runners &&
mkdir -p ~/.local/bin && install -m 755 "$file" ~/.local/bin/ground-control &&
~/.local/bin/ground-control version
```

The sandbox needs [some packages](building.md#packages-for-the-sandbox). `ground-control status` says which are missing.

## macOS

```sh
repo=oknormal/cloudready-ground-control
case $(uname -m) in x86_64) arch=amd64 ;; arm64) arch=arm64 ;; esac
file=ground-control-darwin-$arch
tag=$(curl -sSfLo /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest") && tag=${tag##*/}
url=https://github.com/$repo/releases/download/$tag

cd "$(mktemp -d)" &&
curl -sSfLO "$url/$file" -O "$url/SHA256SUMS" -O "$url/attestations.jsonl" &&
grep " $file\$" SHA256SUMS | shasum -a 256 -c - &&
gh attestation verify "$file" --repo "$repo" --bundle attestations.jsonl \
  --signer-workflow "$repo/.github/workflows/release.yml" --source-ref "refs/tags/$tag" --deny-self-hosted-runners &&
codesign --verify --strict --check-notarization -R=notarized "$file" &&
mkdir -p ~/.local/bin && install -m 755 "$file" ~/.local/bin/ground-control &&
~/.local/bin/ground-control version
```

The program is signed with a Developer ID and notarized by Apple. `codesign -dvv ~/.local/bin/ground-control` shows who signed it. The check of the notarization asks Apple, so it needs a connection. A file that was downloaded with a browser needs one too when it is first run.

## Windows

In PowerShell, on Windows 10 or later:

```powershell
& {
  $ErrorActionPreference = 'Stop'
  $repo = 'oknormal/cloudready-ground-control'
  $machine = (Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Environment').PROCESSOR_ARCHITECTURE
  $arch = if ($machine -eq 'ARM64') { 'arm64' } else { 'amd64' }
  $file = "ground-control-windows-$arch.exe"
  $latest = curl.exe -sSfLo NUL -w '%{url_effective}' "https://github.com/$repo/releases/latest"
  if ($LASTEXITCODE) { throw 'GitHub could not be reached' }
  $tag = $latest.Split('/')[-1]

  Set-Location (New-Item -ItemType Directory (Join-Path $env:TEMP "ground-control-$(Get-Random)"))
  foreach ($name in $file, 'SHA256SUMS', 'attestations.jsonl') {
    curl.exe -sSfLO "https://github.com/$repo/releases/download/$tag/$name"
    if ($LASTEXITCODE) { throw "Downloading $name failed" }
  }
  $sum = (Select-String -Path SHA256SUMS -Pattern "  $file$").Line.Split(' ')[0]
  if ((Get-FileHash $file -Algorithm SHA256).Hash -ne $sum) { throw 'The checksum differs' }
  gh attestation verify $file --repo $repo --bundle attestations.jsonl --signer-workflow "$repo/.github/workflows/release.yml" --source-ref "refs/tags/$tag" --deny-self-hosted-runners
  if ($LASTEXITCODE) { throw 'The check of the attestation failed' }

  $folder = New-Item -ItemType Directory -Force "$env:LOCALAPPDATA\Programs\ground-control"
  Copy-Item $file "$folder\ground-control.exe"
  & "$folder\ground-control.exe" version
}
```

The program is put in `%LocalAppData%\Programs\ground-control`, which isn't in PATH.

The Windows files aren't signed:

- A file that was downloaded with a browser and is opened from Explorer shows "Windows protected your PC". "More info" and then "Run anyway" starts it. Check the file first. The steps above don't mark the file as downloaded, so Windows doesn't ask.
- Where Smart App Control is on, Windows blocks unsigned programs that it doesn't know, and has no exception for a single one.

## Connect it

Copy the setup command in CloudReady and run it in the folder that agents should work in. With several projects, that is the folder that contains them, such as `~/dev`:

```sh
ground-control install --key <key> …
```

To choose another folder than the one you are in, add `--folder <path>`. Ground Control has one folder for all products, and agents can open everything in it. `ground-control folder <path>` changes it later. See [The folder](../README.md#the-folder).

If the folder of the program isn't in your PATH, type the full path instead of `ground-control`: `~/.local/bin/ground-control` on Linux and macOS, and `%LocalAppData%\Programs\ground-control\ground-control.exe` on Windows.

## Without the GitHub CLI

Without `gh`, only the checksum can be checked, which doesn't show who made the file. You can [compile the program yourself](building.md) instead. On Linux and Windows, a build of the tag gives the same file as the release, so you can also [compare the two](building.md#compare-with-a-release).

## Update

Ground Control doesn't update by itself. `ground-control status` says when there is a newer version. For that, it asks github.com for the number of the latest release, without any data about you or your computer.

To update, run `ground-control stop`, then the steps of your system above, then `ground-control start`. Stopping ends the agents that run.

## Uninstall

`ground-control uninstall` disconnects the computer and removes the settings and the autostart. Then delete the program.
