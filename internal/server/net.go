package server

import (
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
)

func remoteIP(r *http.Request) netip.Addr {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	return ap.Addr().Unmap()
}

func isLocalNetwork(a netip.Addr) bool {
	return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast()
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return hostport
}

// fromThisPC is true for a request made on the server PC itself to localhost.
// Checking the host name as well stops websites that point their own domain at
// this PC (DNS rebinding).
func fromThisPC(r *http.Request) bool {
	if isOutside(r) || fromTunnel(r) {
		return false // the tunnel program runs on this PC, its visitors do not
	}
	h := hostOnly(r.Host)
	return remoteIP(r).IsLoopback() && (h == "localhost" || h == "127.0.0.1")
}

// allowedHost accepts localhost and plain IP addresses, never other names.
func allowedHost(r *http.Request) bool {
	h := hostOnly(r.Host)
	if h == "localhost" {
		return true
	}
	a, err := netip.ParseAddr(h)
	return err == nil && isLocalNetwork(a.Unmap())
}

// A Linux PC with Docker or virtual machines has networks that only exist inside
// that PC. Players cannot reach those addresses.
var innerNetwork = regexp.MustCompile(`^(docker\d+|br-[0-9a-f]{12}|veth.*|virbr\d+|podman\d+|lxcbr\d+|lxdbr\d+)$`)

// LANAddresses lists the addresses of this PC on the local network, the most
// likely one first.
func LANAddresses() []string {
	out := []string{}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || innerNetwork.MatchString(i.Name) {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err == nil && p.Addr().Is4() && p.Addr().IsPrivate() {
				out = append(out, p.Addr().String())
			}
		}
	}
	// Opening a UDP socket sends nothing, but shows which address the system
	// would use to reach other networks.
	if c, err := net.Dial("udp4", "192.0.2.1:9"); err == nil {
		main := c.LocalAddr().(*net.UDPAddr).IP.String()
		c.Close()
		slices.SortStableFunc(out, func(a, b string) int {
			if a == main && b != main {
				return -1
			}
			if b == main && a != main {
				return 1
			}
			return 0
		})
	}
	return out
}
