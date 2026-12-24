#!/usr/bin/env bash
# Prints the licenses of everything that is compiled into the files of a release.
set -euo pipefail

GOTOOLCHAIN=go$(awk '$1 == "go" { print $2 }' go.mod)
export GOTOOLCHAIN

section() {
  printf '\n================================================================================\n%s\n================================================================================\n\n' "$1"
  cat "$2"
}

section "CloudReady Outpost" LICENSE
section "internal/systray, a modified copy of fyne.io/systray" internal/systray/LICENSE
section "Plus Jakarta Sans, the letters in the window" internal/window/page/LICENSE-plus-jakarta-sans.txt
section "Go and its standard library" "$(go env GOROOT)/LICENSE"
for of in "linux ./cmd/outpost" "linux ./cmd/outpost-window" "darwin ./cmd/outpost" "windows ./cmd/outpost"; do
  GOOS=${of% *} go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' "${of#* }"
done | sort -u | while read -r module version dir; do
  section "$module $version" "$dir/LICENSE"
done
