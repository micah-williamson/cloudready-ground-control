package browser

import (
	"fmt"
	"strings"
)

// profile is for sandbox-exec of macOS. It is made on every system, so that its test runs everywhere.
//
// A browser needs too many services of macOS to name each. So what isn't about files, the network and other programs stays open here, unlike in the
// profile for the commands of an agent.
func profile(dir, app, helper string, closed []string, gate int) string {
	q := func(p string) string { return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(p) + `"` }
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n\n; Files. The later rule counts\n(deny file-write*)\n(deny file-read-data file-read-xattr")
	for _, p := range append([]string{"/Users", "/Volumes", "/private/var/root", "/private/tmp", "/private/var/tmp"}, closed...) {
		fmt.Fprintf(&b, "\n  (subpath %s)", q(p))
	}
	fmt.Fprintf(&b, ")\n(allow file-read* file-write* (subpath %s))\n(allow file-read* (literal %s) (subpath %s))\n", q(dir), q(helper), q(app))
	b.WriteString("(allow file-write-data file-ioctl (literal \"/dev/null\") (literal \"/dev/zero\") (literal \"/dev/dtracehelper\") (literal \"/dev/tty\"))\n")
	fmt.Fprintf(&b, `
; The network is the gate, and nothing else. Names can't be looked up either
(deny network*)
(allow network-outbound (remote ip "localhost:%d"))
(allow network* (local unix-socket (subpath %s)))
(allow network-outbound (remote unix-socket (subpath %s)))
(deny mach-lookup
  (global-name "com.apple.nsurlsessiond")
  (global-name "com.apple.nsurlstoraged")
  (global-name "com.apple.networkd")
  (global-name "com.apple.dnssd.service")
  (global-name "com.apple.SystemConfiguration.DNSConfiguration"))

; No other program is started or told something, and no login is read
(deny appleevent-send)
(deny lsopen)
(deny job-creation)
(deny process-exec*)
(allow process-exec* (literal %s) (subpath %s))
(deny mach-lookup
  (global-name "com.apple.coreservices.appleevents")
  (global-name "com.apple.coreservices.quarantine-resolver")
  (global-name "com.apple.SecurityServer")
  (global-name "com.apple.securityd.xpc")
  (global-name "com.apple.screencapture.interactive")
  (global-name "com.apple.replayd"))
`, gate, q(dir), q(dir), q(helper), q(app))
	return b.String()
}
