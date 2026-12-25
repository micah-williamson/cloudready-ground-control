// Package page is the page that both windows of Outpost show. It is one file, and loads nothing.
package page

import (
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"strings"
)

//go:embed page.html
var source string

// The letters of the site, with their license beside them.
//
//go:embed plus-jakarta-sans.woff2
var font []byte

// HTML gives the page of the small window, or that of the settings. It only differs in what the page is told about that. Its policy only allows the script and the style that are in it, by their hashes, so nothing else could run in it.
func HTML(settings bool) string {
	class := ""
	if settings {
		class = "apart"
	}
	html := strings.Replace(source, "{font}", base64.StdEncoding.EncodeToString(font), 1)
	html = strings.Replace(html, "{class}", class, 1)
	return strings.Replace(html, "{policy}", "default-src 'none'; script-src "+hash(html, "script")+"; style-src "+hash(html, "style")+
		"; font-src data:; base-uri 'none'; form-action 'none'", 1)
}

func hash(html, tag string) string {
	_, rest, _ := strings.Cut(html, "<"+tag+">")
	inside, _, _ := strings.Cut(rest, "</"+tag+">")
	sum := sha256.Sum256([]byte(inside))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}
