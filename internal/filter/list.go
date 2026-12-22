package filter

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Start is the list that people begin with: where developers get packages and read documentation. Each is a name on its own, because everybody can
// have something under names such as *.githubusercontent.com or *.amazonaws.com. Some still take data, GitHub above all, and the README says so.
var Start = []string{
	// Code
	"github.com", "api.github.com", "codeload.github.com", "raw.githubusercontent.com", "objects.githubusercontent.com",
	"release-assets.githubusercontent.com", "gitlab.com",
	// JavaScript
	"registry.npmjs.org", "registry.yarnpkg.com", "nodejs.org", "jsr.io", "npm.jsr.io", "cdn.playwright.dev",
	// Python
	"pypi.org", "files.pythonhosted.org",
	// Go
	"go.dev", "golang.org", "proxy.golang.org", "sum.golang.org", "pkg.go.dev",
	// Rust
	"crates.io", "index.crates.io", "static.crates.io", "static.rust-lang.org", "docs.rs",
	// Ruby, PHP, Java, .NET
	"rubygems.org", "index.rubygems.org", "packagist.org", "repo.packagist.org", "repo.maven.apache.org", "repo1.maven.org", "plugins.gradle.org",
	"services.gradle.org", "api.nuget.org",
	// Documentation
	"developer.mozilla.org", "docs.python.org", "doc.rust-lang.org", "docs.github.com", "stackoverflow.com",
}

// ClaudeCode is what Claude Code itself needs: its model and its login. Commands don't get these: anyone with a key of their own could have data
// sent to them there.
var ClaudeCode = []string{"api.anthropic.com", "platform.claude.com", "claude.ai"}

var label = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?$`)

// Name gives the name of a website in the form in which it is compared, or false when it isn't one, such as an IP address in any of its forms.
func Name(text string) (string, bool) {
	name := strings.ToLower(strings.TrimSuffix(text, "."))
	labels := strings.Split(name, ".")
	if len(name) > 253 || len(labels) < 2 {
		return "", false
	}
	for _, l := range labels {
		if !label.MatchString(l) {
			return "", false
		}
	}
	if labels[len(labels)-1][0] <= '9' { // 127.1 and 0x7f.0.0.0x1 are addresses too
		return "", false
	}
	return name, true
}

// Entry reads what a person typed or pasted, and gives what goes on the list: a name, or "*." and a name for everything below it.
func Entry(text string) (string, error) {
	text = strings.TrimSpace(text)
	if strings.Contains(text, "://") {
		u, err := url.Parse(text)
		if err != nil || u.User != nil || u.Scheme != "https" && u.Scheme != "http" {
			return "", fmt.Errorf("%q isn't the address of a website", text)
		}
		text = u.Host
	}
	text, _, _ = strings.Cut(text, "/")
	if host, port, err := net.SplitHostPort(text); err == nil {
		if port != "443" && port != "80" {
			return "", errors.New("only the usual ports of websites are open, 443 and 80")
		}
		text = host
	}
	if _, err := netip.ParseAddr(strings.Trim(text, "[]")); err == nil {
		return "", errors.New("an IP address can't be on the list. Use the name of the website")
	}
	below, all := strings.CutPrefix(text, "*.")
	name, ok := Name(below)
	switch {
	case strings.ContainsFunc(text, func(r rune) bool { return r > 127 }):
		return "", fmt.Errorf("write %q in the form that starts with xn--, because other letters can look the same", text)
	case !ok:
		return "", fmt.Errorf("%q isn't the name of a website, such as example.com or *.example.com", text)
	case all:
		return "*." + name, nil
	}
	return name, nil
}

// On says whether a name is on a list. example.com is only that one, and *.example.com is everything below it.
func On(list []string, name string) bool {
	return slices.ContainsFunc(list, func(entry string) bool {
		if below, all := strings.CutPrefix(entry, "*"); all {
			return strings.HasSuffix(name, below) && len(name) > len(below)
		}
		return entry == name
	})
}
