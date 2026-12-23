# Building Ground Control

Ground Control is a single Go program. Building it requires Git and Go. All dependencies are Go modules, pinned by version and checksum in [`go.mod`](../go.mod) and [`go.sum`](../go.sum).

## Go

Install Go from [go.dev/dl](https://go.dev/dl/). `go.mod` names the exact version that is used. Go 1.21 and later download that version by themselves when an older one is installed.

Some distributions turn off this download. If Go reports that `go.mod` requires a newer version, run `export GOTOOLCHAIN=auto` first.

## Get the source

```sh
git clone https://github.com/oknormal/cloudready-ground-control.git
cd cloudready-ground-control
```

## Linux

```sh
CGO_ENABLED=0 go build -trimpath ./cmd/ground-control
```

This creates the file `ground-control`. It is statically linked, so the same file runs on all distributions, including those with musl. `file ground-control` shows `statically linked`.

`CGO_ENABLED=0` is required: the sandbox refuses to start with a dynamically linked build.

### Packages for the sandbox

| Distribution | Command |
| --- | --- |
| Ubuntu, Debian | `sudo apt install bubblewrap passt iproute2 util-linux` |
| Fedora | `sudo dnf install bubblewrap passt iproute util-linux` |
| Arch Linux | `sudo pacman -S bubblewrap passt iproute2 util-linux` |
| Alpine Linux | `sudo apk add bash bubblewrap passt iproute2 util-linux-misc` |

The sandbox also uses `/dev/fuse`. On most distributions it is there without a package. The packages of FUSE itself, such as `fuse3`, aren't needed.

`ground-control install` and `ground-control status` check the sandbox. If something is missing, they show what it is and, where known, the command to fix it. Ground Control doesn't install packages or change system settings.

## macOS

```sh
xcode-select --install
go build -trimpath ./cmd/ground-control
```

The menu bar icon uses the frameworks of macOS and requires the Xcode command line tools. With `CGO_ENABLED=0`, the program builds without them and has no icon.

Releases are built with `MACOSX_DEPLOYMENT_TARGET=13.0`, so that they run on macOS 13 and later.

## Windows

In PowerShell:

```powershell
go build -trimpath ./cmd/ground-control
```

This creates `ground-control.exe`. A C compiler isn't required.

### The sandbox on Windows

The sandbox is a part of Windows, so there is nothing to build. It requires:

- Windows 11, version 24H2 or later, with the updates of October 2026 or later. It needs no administrator rights.
- PowerShell 7, or Git for Windows 2.98 or later. `winget install --id Microsoft.PowerShell` installs PowerShell 7.

Older versions of Windows and Windows Server have no such sandbox. Agents run without it there, and `ground-control install` and `ground-control status` say so. Where Windows has the sandbox and something is missing, no agent starts, and both commands show how to fix it.

In the sandbox, agents can't reach a server on the same computer. A CloudReady that runs there only works with the agent's internet on "Only these websites" or "Never".

## Tests

```sh
go vet ./...
go test ./...
```

On Linux, run them with `CGO_ENABLED=0`:

```sh
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go test ./...
```

Tests that need something the computer doesn't have are skipped. `go test -v ./...` shows which ones and why. On Linux, the sandbox tests need the packages above and `curl`, `git`, `python3` and `procps`. The tests of the icon need `dbus-daemon`. On Windows, the sandbox tests need the sandbox and `git`.

The tests use temporary folders and don't change your settings. `GROUND_CONTROL_TEST_LOGIN=1` enables an additional test that starts and removes a real service in your account.

## Cross-compiling

Set `GOOS` and `GOARCH`:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o dist/ground-control-linux-arm64 ./cmd/ground-control
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o dist/ground-control-windows-amd64.exe ./cmd/ground-control
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -o dist/ground-control-darwin-arm64 ./cmd/ground-control
```

Ground Control supports `linux`, `windows` and `darwin`, each with `amd64` and `arm64`. A macOS build from another system has no menu bar icon.

## Reproducible builds

The same source, Go version and options produce the same file, regardless of the computer and the folder. This applies to Linux and Windows, and to macOS with `CGO_ENABLED=0`.

This is the build with everything fixed that affects the result, for version `1.2.3` as an example:

```sh
git checkout v1.2.3
unset GOFLAGS GOEXPERIMENT GOAMD64 GOARM64 GOFIPS140
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOTOOLCHAIN=go1.27.5 \
  go build -trimpath -buildvcs=false -ldflags "-X main.version=1.2.3" -o ground-control ./cmd/ground-control
sha256sum ground-control
```

- `GOTOOLCHAIN` is the version in `go.mod` of that source. It also replaces a Go that a distribution has modified.
- `-trimpath` leaves out the path of the source folder.
- `-buildvcs=false` leaves out the state of the Git repository.
- `main.version` is the version that `ground-control version` shows. Without it, the version is `0.1.0-dev`.

### Compare with a release

Build the tag of the release as above, with the `GOOS` and `GOARCH` of the file, and compare the SHA-256 checksum with the one in `SHA256SUMS` of the release. Releases are built with [this script](../.github/scripts/build.sh).

If they differ, `go version -m <file>` shows the Go version, the modules and the build settings of each file.

### macOS

A macOS build with the menu bar icon, like the one in a release, can't be compared this way. It contains code from the C compiler and the macOS SDK, which differ between versions of Xcode, and a signature that only the publisher can create. `go version -m` still shows its Go version, modules and build settings.
