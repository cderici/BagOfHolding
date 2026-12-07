package server

import (
	"net/http"
	"net/netip"
	"strings"
)

// peerAddr returns the address of the connection's other end.
func peerAddr(remote string) netip.Addr {
	if ap, err := netip.ParseAddrPort(remote); err == nil {
		return ap.Addr().Unmap()
	}
	a, _ := netip.ParseAddr(remote)
	return a.Unmap()
}

// trusted reports whether a is the address of one of the proxies.
func trusted(a netip.Addr, proxies []netip.Prefix) bool {
	if !a.IsValid() {
		return false
	}
	for _, p := range proxies {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// parseHop parses one X-Forwarded-For entry: an IPv4 address, an IPv6
// address, either with a port ("1.2.3.4:5", "[2001:db8::1]:5"), or an IPv6
// address in brackets without a port. Addresses with a zone are refused.
func parseHop(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	var a netip.Addr
	if ap, err := netip.ParseAddrPort(s); err == nil {
		a = ap.Addr()
	} else if inner, ok := strings.CutPrefix(s, "["); ok {
		inner, ok = strings.CutSuffix(inner, "]")
		v6, err := netip.ParseAddr(inner)
		if !ok || err != nil || !v6.Is6() {
			return netip.Addr{}, false
		}
		a = v6
	} else if a, err = netip.ParseAddr(s); err != nil {
		return netip.Addr{}, false
	}
	if a.Zone() != "" {
		return netip.Addr{}, false
	}
	return a.Unmap(), true
}

// realClientIP walks X-Forwarded-For from the right while each address is
// a trusted proxy, and returns the first address that isn't. A malformed
// entry stops the walk at the proxy that added it, so the result is never
// an address the client wrote to the left of an untrusted hop. Only the
// trusted suffix of the header is read, so the work doesn't grow with
// what an untrusted client sends.
func realClientIP(peer netip.Addr, xff []string, proxies []netip.Prefix) netip.Addr {
	cur := peer
	for l := len(xff) - 1; l >= 0; l-- {
		line := xff[l]
		for trusted(cur, proxies) {
			i := strings.LastIndexByte(line, ',')
			a, ok := parseHop(line[i+1:])
			if !ok {
				return cur
			}
			cur = a
			if i < 0 {
				break
			}
			line = line[:i]
		}
		if !trusted(cur, proxies) {
			return cur
		}
	}
	return cur
}

// requestScheme returns the last X-Forwarded-Proto value when a trusted
// proxy sent the header. Otherwise it is "http": the server itself only
// listens over plain TCP.
func requestScheme(r *http.Request, peer netip.Addr, proxies []netip.Prefix) string {
	if trusted(peer, proxies) {
		if vals := r.Header.Values("X-Forwarded-Proto"); len(vals) > 0 {
			last := vals[len(vals)-1]
			return strings.ToLower(strings.TrimSpace(last[strings.LastIndexByte(last, ',')+1:]))
		}
	}
	return "http"
}

// ipKey groups IPv6 clients by /64, since one host usually holds a whole
// /64; IPv4 clients are keyed by address.
func ipKey(a netip.Addr) string {
	if a.Is6() {
		p, _ := a.Prefix(64)
		return p.String()
	}
	return a.String()
}
