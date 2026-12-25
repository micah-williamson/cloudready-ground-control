# Building Outpost

Outpost is a single Go program. Building it requires Git and Go. All dependencies are Go modules, pinned by version and checksum in [`go.mod`](../go.mod) and [`go.sum`](../go.sum).

## Go

Install Go from [go.dev/dl](https://go.dev/dl/). `go.mod` names the exact version that is used. Go 1.21 and later download that version by themselves when an older one is installed.

Some distributions turn off this download. If Go reports that `go.mod` requires a newer version, run `export GOTOOLCHAIN=auto` first.

## Get the source

```sh
git clone https://github.com/oknormal/cloudready-outpost.git
cd cloudready-outpost
```

## Linux

```sh
CGO_ENABLED=0 go build -trimpath ./cmd/outpost
```

This creates the file `outpost`. It is statically linked, so the same file runs on all distributions, including those with musl. `file outpost` shows `statically linked`.

`CGO_ENABLED=0` is required: the sandbox refuses to start with a dynamically linked build.

### The window

```sh
CGO_ENABLED=0 go build -trimpath ./cmd/outpost-window
```

This creates `outpost-window`, which shows the window that the icon opens, and that of the settings. Put it in the same folder as `outpost`, and build both from the same source: Outpost only opens the one of its own version. Without it, the icon only has a [menu](../README.md#when-there-is-a-menu-instead). `outpost-window check` says whether it finds its libraries, and needs no screen.

It is a program of its own because it can't be static: it uses GTK 3 and WebKitGTK 4.1 of the desktop. Outpost starts it when it has something to show, and it ends 5 minutes after both were closed. Both talk over its input and output, so there is no port and no socket that another program could reach. The window gets what it shows, and can only ask for the things in [`action.go`](../internal/window/action.go). Outpost checks each against what the window shows at that moment.

`outpost open` opens the window of the Outpost that runs. It is what the entry among the apps does, which `outpost start` adds and `outpost uninstall` removes. It uses the socket of `outpost status`, in the folder of the settings. Only you can open that, and the sandbox closes it for agents. All that such a message can do is to open the window: it answers no question.

The page in both is [one file](../internal/window/page/page.html). It loads nothing, and opens no other page.

The libraries are loaded with [purego](https://github.com/ebitengine/purego) and not with cgo. So neither a C compiler nor the headers of GTK are needed, the window can be cross-compiled, and its builds are reproducible as well. purego is one module without further dependencies. It only loads libraries and calls them, and has no code for the network or for files.

To run it, the desktop needs one of these packages, which many have already:

| Distribution | Package |
| --- | --- |
| Ubuntu 22.04 and later, Debian 12 and later | `libwebkit2gtk-4.1-0` |
| Fedora | `webkit2gtk4.1` |
| Arch Linux | `webkit2gtk-4.1` |

It needs glibc, so Alpine Linux only has the menu.

It was tried on Ubuntu 24.04 with GNOME 46 and KDE Plasma 5.27, each on Wayland and on X11, and with Cinnamon 6.0, Xfce 4.18 and MATE.

To look at the window with made-up agents, without Outpost, run `go run ./internal/window/testdata/try ./outpost-window needs-you`. Type `open settings` for the settings.

### Packages for the sandbox

| Distribution | Command |
| --- | --- |
| Ubuntu, Debian | `sudo apt install bubblewrap passt iproute2 util-linux` |
| Fedora | `sudo dnf install bubblewrap passt iproute util-linux` |
| Arch Linux | `sudo pacman -S bubblewrap passt iproute2 util-linux` |
| Alpine Linux | `sudo apk add bash bubblewrap passt iproute2 util-linux-misc` |

The sandbox also uses `/dev/fuse`. On most distributions it is there without a package. The packages of FUSE itself, such as `fuse3`, aren't needed.

`outpost install` and `outpost status` check the sandbox. If something is missing, they show what it is and, where known, the command to fix it. Outpost doesn't install packages or change system settings.

## macOS

```sh
xcode-select --install
go build -trimpath ./cmd/outpost
```

The menu bar icon and its window use the frameworks of macOS and require the Xcode command line tools. With `CGO_ENABLED=0`, the program builds without them and has neither.

The window is a part of `outpost` here, with the same page as on Linux. It is a WKWebView, the web view of macOS, so no library is added for it. While the settings are open, Outpost is in the Dock. So far, nobody has looked at it on a Mac.

Releases are built with `MACOSX_DEPLOYMENT_TARGET=13.0`, so that they run on macOS 13 and later.

## Windows

In PowerShell:

```powershell
go build -trimpath ./cmd/outpost
```

This creates `outpost.exe`. A C compiler isn't required.

### The window on Windows

The window is a part of `outpost.exe`, with the same page as on Linux. It is in WebView2, the web view of Microsoft Edge. Windows 11 has it, and so do most computers with Windows 10. Outpost doesn't install it: without it, the icon only has the menu.

Programs mostly use WebView2 with a library around it and with Microsoft's `WebView2Loader.dll`. Outpost holds a login, so it has neither. [`webview2.go`](../internal/window/webview2.go) calls the few functions that it needs by itself, without cgo, so the build stays reproducible. Their numbers are from `WebView2.h` of the [SDK](https://www.nuget.org/packages/Microsoft.Web.WebView2) 1.0.4443.33. Microsoft doesn't change them, and adds what is new under new names. WebView2 itself is updated by Windows, and 112 is the oldest version that has all of them.

WebView2 always wants a folder for its data. It gets `window` in the folder of Outpost, in private mode, and that is deleted when Outpost ends. It is started so that it finds no address on the internet, and without the tools for developers.

So far, the window has only been tried in Wine, with WebView2 112 and without the sandbox of the browser, which Wine can't run. Nobody has looked at it on Windows itself.

To look at the window with made-up agents on Windows or macOS, without Outpost, run `go run ./internal/window/testdata/try needs-you`.

### The sandbox on Windows

The sandbox is a part of Windows, so there is nothing to build. It requires:

- Windows 11, version 24H2 or later, with the updates of October 2026 or later. It needs no administrator rights.
- PowerShell 7, or Git for Windows 2.98 or later. `winget install --id Microsoft.PowerShell` installs PowerShell 7.

Older versions of Windows and Windows Server have no such sandbox. Agents run without it there, and `outpost install` and `outpost status` say so. Where Windows has the sandbox and something is missing, no agent starts, and both commands show how to fix it.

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

Tests that need something the computer doesn't have are skipped. `go test -v ./...` shows which ones and why. On Linux, the sandbox tests need the packages above and `curl`, `git`, `python3` and `procps`. The tests of the icon need `dbus-daemon`, and those of the window need `Xvfb` and WebKitGTK 4.1. On Windows, the sandbox tests need the sandbox and `git`, and that of the window needs WebView2. On Windows and macOS, the window comes up on the screen for a few seconds.

The tests use temporary folders and don't change your settings. `OUTPOST_TEST_LOGIN=1` enables an additional test that starts and removes a real service in your account.

The tests of the Docker for agents need the internet, and a folder that keeps its programs between them: `OUTPOST_TEST_DOCKER=~/.cache/outpost-test-docker go test ./internal/sandbox`. That downloads about 330 MB once. Those in `internal/claude` need a folder that has them already.

## Cross-compiling

Set `GOOS` and `GOARCH`:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o dist/outpost-linux-arm64 ./cmd/outpost
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o dist/outpost-windows-amd64.exe ./cmd/outpost
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -o dist/outpost-darwin-arm64 ./cmd/outpost
```

Outpost supports `linux`, `windows` and `darwin`, each with `amd64` and `arm64`. A macOS build from another system has no menu bar icon and no window.

## Reproducible builds

The same source, Go version and options produce the same file, regardless of the computer and the folder. This applies to Linux and Windows, and to macOS with `CGO_ENABLED=0`.

This is the build with everything fixed that affects the result, for version `1.2.3` as an example:

```sh
git checkout v1.2.3
unset GOFLAGS GOEXPERIMENT GOAMD64 GOARM64 GOFIPS140
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOTOOLCHAIN=go1.27.5 \
  go build -trimpath -buildvcs=false -ldflags "-X main.version=1.2.3" -o outpost ./cmd/outpost
sha256sum outpost
```

For `outpost-window`, it is the same with `./cmd/outpost-window`.

- `GOTOOLCHAIN` is the version in `go.mod` of that source. It also replaces a Go that a distribution has modified.
- `-trimpath` leaves out the path of the source folder.
- `-buildvcs=false` leaves out the state of the Git repository.
- `main.version` is the version that `outpost version` shows. Without it, the version is `0.2.0-dev`.

### Compare with a release

Build the tag of the release as above, with the `GOOS` and `GOARCH` of the file, and compare the SHA-256 checksum with the one in `SHA256SUMS` of the release. Releases are built with [this script](../.github/scripts/build.sh).

If they differ, `go version -m <file>` shows the Go version, the modules and the build settings of each file.

### macOS

A macOS build with the menu bar icon, like the one in a release, can't be compared this way. It contains code from the C compiler and the macOS SDK, which differ between versions of Xcode, and a signature that only the publisher can create. `go version -m` still shows its Go version, modules and build settings.
