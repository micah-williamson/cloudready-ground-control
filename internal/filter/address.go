package filter

import (
	"errors"
	"net"
	"net/netip"
	"slices"
)

var errLocal = errors.New("it leads to this computer or the local network")

func prefixes(list ...string) (all []netip.Prefix) {
	for _, p := range list {
		all = append(all, netip.MustParsePrefix(p))
	}
	return all
}

// What isn't on the public internet, from the registries of IANA for special addresses.
var special = prefixes("0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24",
	"192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/3",
	// Of IPv6, only 2000::/3 is public. In there: Teredo and others, documentation, and 6to4, which has an IPv4 address in it
	"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
	// Azure answers here with the settings of a virtual machine
	"168.63.129.16/32")

var (
	public6 = netip.MustParsePrefix("2000::/3")
	nat64   = netip.MustParsePrefix("64:ff9b::/96") // How a network with only IPv6 reaches an IPv4 address, which is at its end
)

func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if nat64.Contains(ip) {
		b := ip.As16()
		ip = netip.AddrFrom4([4]byte(b[12:]))
	}
	in := func(p netip.Prefix) bool { return p.Contains(ip) }
	return ip.IsValid() && ip.Zone() == "" && (ip.Is4() || public6.Contains(ip)) && !slices.ContainsFunc(special, in)
}

// outside says whether an address is on the public internet, and neither this computer nor something next to it: those can have public addresses
// too, above all with IPv6. It looks each time, because a computer changes its network.
func outside(ip netip.Addr) bool {
	if !public(ip) {
		return false
	}
	own, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range own {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		at, _ := netip.AddrFromSlice(n.IP)
		bits, _ := n.Mask.Size()
		if at = at.Unmap(); at == ip.Unmap() {
			return false
		}
		// Some VPNs give themselves a network as large as the internet
		if near, err := at.Prefix(bits); err == nil && bits >= 16 && near.Contains(ip.Unmap()) {
			return false
		}
	}
	return true
}
