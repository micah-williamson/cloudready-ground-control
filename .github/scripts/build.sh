#!/usr/bin/env bash
# Builds the files of a release into dist/, with the options of "Reproducible builds" in docs/building.md.
# Usage: VERSION=1.2.3 .github/scripts/build.sh linux windows darwin
set -euo pipefail

unset GOFLAGS GOEXPERIMENT GOAMD64 GOARM64 GOFIPS140
GOTOOLCHAIN=go$(awk '$1 == "go" { print $2 }' go.mod)
export GOTOOLCHAIN

for os in "$@"; do
  for arch in amd64 arm64; do
    name=outpost-$os-$arch
    cgo=0
    case $os in
      windows) name=$name.exe ;;
      darwin)
        # The menu bar icon uses the frameworks of macOS, so this needs cgo and a Mac. The oldest macOS is the one that Go supports,
        # and not the one of the computer that builds.
        cgo=1
        export MACOSX_DEPLOYMENT_TARGET=13.0
        ;;
    esac
    CGO_ENABLED=$cgo GOOS=$os GOARCH=$arch go build -trimpath -buildvcs=false -ldflags "-X main.version=$VERSION" -o "dist/$name" ./cmd/outpost
    # The window is a program of its own, because it uses the libraries of the desktop, and Outpost itself is static
    if [ "$os" = linux ]; then
      CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -buildvcs=false -ldflags "-X main.version=$VERSION" -o "dist/outpost-window-linux-$arch" ./cmd/outpost-window
    fi
  done
done
