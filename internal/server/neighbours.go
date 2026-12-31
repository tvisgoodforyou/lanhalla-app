package server

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

// One Lanhalla per network. Before it opens its data, Lanhalla asks every address
// on its own network whether a Lanhalla answers there. It uses the port that phones
// use too, so this needs no extra port or firewall rule and also finds old versions.
//
// It is a help against a mistake, not a lock: anyone can change the program, and
// any device can answer like Lanhalla. So nothing of the answer is shown or opened,
// and the organiser can start anyway.

// DefaultPort is the port of Lanhalla, unless the organiser chose another one.
const DefaultPort = 8420

const (
	neighbourWait = 1500 * time.Millisecond // for a device that does not answer
	neighbourMax  = 8 * time.Second         // for everything together
	neighbourPool = 256                     // how many at a time
)

// FindNeighbour gives the address (host:port) of another Lanhalla on the network
// of this PC, or "". The port is the one of this Lanhalla, which is skipped here.
func FindNeighbour(ctx context.Context, port int) string {
	return askNeighbours(ctx, neighbours(ownPrefixes(), port))
}

// ownPrefixes lists the private networks this PC is in, with its own address.
func ownPrefixes() []netip.Prefix {
	var out []netip.Prefix
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 || innerNetwork.MatchString(i.Name) {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err == nil && p.Addr().Is4() && p.Addr().IsPrivate() {
				out = append(out, p)
			}
		}
	}
	return out
}

// neighbours lists where another Lanhalla can be. Of a network with more than
// 1022 addresses it takes only the 254 around this PC.
func neighbours(own []netip.Prefix, port int) []string {
	ports := []int{port}
	out := []string{}
	if port != DefaultPort {
		ports = append(ports, DefaultPort)
		out = append(out, "127.0.0.1:"+strconv.Itoa(DefaultPort)) // on this PC itself
	}
	seen := map[netip.Addr]bool{}
	for _, p := range own {
		seen[p.Addr()] = true
	}
	for _, p := range own {
		bits := p.Bits()
		if bits < 22 {
			bits = 24
		}
		area := netip.PrefixFrom(p.Addr(), bits).Masked()
		for a := area.Addr(); area.Contains(a); a = a.Next() {
			// The first and last address are no devices, except in the tiniest networks.
			edge := bits < 31 && (a == area.Addr() || !area.Contains(a.Next()))
			if edge || seen[a] {
				continue
			}
			seen[a] = true
			for _, n := range ports {
				out = append(out, netip.AddrPortFrom(a, uint16(n)).String())
			}
		}
	}
	return out
}

// askNeighbours gives the first address where a Lanhalla answers.
func askNeighbours(ctx context.Context, where []string) string {
	ctx, stop := context.WithTimeout(ctx, neighbourMax)
	defer stop()
	client := &http.Client{
		Transport: &http.Transport{ // without a proxy: these are all on the own network
			DialContext:            (&net.Dialer{Timeout: neighbourWait}).DialContext,
			DisableKeepAlives:      true,
			MaxResponseHeaderBytes: 16 << 10,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	todo := make(chan string)
	found := make(chan string, 1)
	var wg sync.WaitGroup
	for range min(neighbourPool, len(where)) {
		wg.Go(func() {
			for at := range todo {
				if isLanhalla(ctx, client, at) {
					select {
					case found <- at:
					default:
					}
					stop()
				}
			}
		})
	}
	for _, at := range where {
		select {
		case todo <- at:
			continue
		case <-ctx.Done():
		}
		break
	}
	close(todo)
	wg.Wait()
	select {
	case at := <-found:
		return at
	default:
		return ""
	}
}

func isLanhalla(ctx context.Context, c *http.Client, at string) bool {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+at+"/api/public", nil)
	if err != nil {
		return false
	}
	res, err := c.Do(r)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK && res.Header.Get("X-App") == "Lanhalla"
}
