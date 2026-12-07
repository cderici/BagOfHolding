package server

import (
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func TestRealClientIP(t *testing.T) {
	proxies := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fd00::/64")}
	cases := []struct {
		name string
		peer string
		xff  []string
		want string
	}{
		{"untrusted peer ignores header", "198.51.100.1", []string{"1.2.3.4"}, "198.51.100.1"},
		{"one proxy", "10.0.0.1", []string{"203.0.113.7"}, "203.0.113.7"},
		{"client-written entry left of the real one", "10.0.0.1", []string{"6.6.6.6, 203.0.113.7"}, "203.0.113.7"},
		{"two proxies", "10.0.0.1", []string{"203.0.113.7, 10.0.0.2"}, "203.0.113.7"},
		{"several header lines in order", "10.0.0.1", []string{"6.6.6.6", "203.0.113.7, 10.0.0.2"}, "203.0.113.7"},
		{"walk crosses header lines", "10.0.0.1", []string{"203.0.113.7", "10.0.0.2"}, "203.0.113.7"},
		{"IPv6 zone with brackets and port", "10.0.0.1", []string{"[fe80::1%eth0]:443"}, "10.0.0.1"},
		{"IPv4 in brackets", "10.0.0.1", []string{"[1.2.3.4]"}, "10.0.0.1"},
		{"unclosed bracket", "10.0.0.1", []string{"[2001:db8::1"}, "10.0.0.1"},
		{"IPv6 in brackets without port", "10.0.0.1", []string{"[2001:db8::1]"}, "2001:db8::1"},
		{"empty entry", "10.0.0.1", []string{"203.0.113.7, "}, "10.0.0.1"},
		{"entry with port", "10.0.0.1", []string{"203.0.113.7:5555"}, "203.0.113.7"},
		{"IPv6 in brackets with port", "10.0.0.1", []string{"[2001:db8::1]:443"}, "2001:db8::1"},
		{"bare IPv6", "10.0.0.1", []string{"2001:db8::1"}, "2001:db8::1"},
		{"IPv4-mapped IPv6", "10.0.0.1", []string{"::ffff:203.0.113.7"}, "203.0.113.7"},
		{"IPv4-mapped trusted peer", "::ffff:10.0.0.1", []string{"203.0.113.7"}, "203.0.113.7"},
		{"IPv6 proxy", "fd00::5", []string{"203.0.113.7"}, "203.0.113.7"},
		{"malformed entry stops at the proxy", "10.0.0.1", []string{"203.0.113.7, garbage"}, "10.0.0.1"},
		{"malformed behind a second proxy", "10.0.0.1", []string{"garbage, 10.0.0.2"}, "10.0.0.2"},
		{"all trusted", "10.0.0.1", []string{"10.0.0.3, 10.0.0.2"}, "10.0.0.3"},
		{"no header", "10.0.0.1", nil, "10.0.0.1"},
		{"zone is malformed", "10.0.0.1", []string{"fe80::1%eth0"}, "10.0.0.1"},
	}
	for _, tc := range cases {
		got := realClientIP(netip.MustParseAddr(tc.peer).Unmap(), tc.xff, proxies)
		if got.String() != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

// realClientIPSimple is the plain statement of the rule: split every line
// into entries, then walk from the right.
func realClientIPSimple(peer netip.Addr, xff []string, proxies []netip.Prefix) netip.Addr {
	var hops []string
	for _, line := range xff {
		hops = append(hops, strings.Split(line, ",")...)
	}
	cur := peer
	for i := len(hops) - 1; i >= 0 && trusted(cur, proxies); i-- {
		a, ok := parseHop(hops[i])
		if !ok {
			return cur
		}
		cur = a
	}
	return cur
}

// TestRealClientIPMatchesSimple checks the header walk, which reads only
// the trusted suffix, against the plain version on random headers.
func TestRealClientIPMatchesSimple(t *testing.T) {
	proxies := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fd00::/64")}
	entry := rapid.SampledFrom([]string{
		"10.0.0.2", " 10.0.0.3 ", "10.0.0.4:80", "fd00::7", "[fd00::8]:443",
		"203.0.113.7", "2001:db8::1", "[2001:db8::2]:9", "::ffff:10.0.0.5",
		"", " ", "junk", "[1.2.3.4]", "fe80::1%eth0",
	})
	rapid.Check(t, func(rt *rapid.T) {
		lines := rapid.SliceOfN(rapid.Custom(func(t *rapid.T) string {
			return strings.Join(rapid.SliceOfN(entry, 1, 4).Draw(t, "entries"), ",")
		}), 0, 3).Draw(rt, "lines")
		peer := netip.MustParseAddr(rapid.SampledFrom([]string{"10.0.0.1", "fd00::1", "203.0.113.200"}).Draw(rt, "peer"))
		if got, want := realClientIP(peer, lines, proxies), realClientIPSimple(peer, lines, proxies); got != want {
			rt.Fatalf("lines %q peer %s: got %s, want %s", lines, peer, got, want)
		}
	})
}

func TestRateLimitKeyIsSlash64ForIPv6(t *testing.T) {
	cases := map[string]string{
		"2001:db8:1:2:aaaa::1": "2001:db8:1:2::/64",
		"2001:db8:1:2:bbbb::9": "2001:db8:1:2::/64",
		"203.0.113.7":          "203.0.113.7",
	}
	for in, want := range cases {
		if got := ipKey(netip.MustParseAddr(in)); got != want {
			t.Errorf("ipKey(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestRequestScheme(t *testing.T) {
	proxies := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	cases := []struct {
		name  string
		peer  string
		proto []string
		want  string
	}{
		{"direct, no header", "192.0.2.5", nil, "http"},
		{"untrusted peer claims https", "192.0.2.5", []string{"https"}, "http"},
		{"trusted proxy without header", "10.0.0.1", nil, "http"},
		{"trusted proxy says https", "10.0.0.1", []string{"https"}, "https"},
		{"capitals and spaces", "10.0.0.1", []string{" HTTPS "}, "https"},
		{"last value of a list", "10.0.0.1", []string{"http, https"}, "https"},
		{"last header line", "10.0.0.1", []string{"https", "http"}, "http"},
	}
	for _, c := range cases {
		r, _ := http.NewRequest("GET", "/", nil)
		for _, v := range c.proto {
			r.Header.Add("X-Forwarded-Proto", v)
		}
		if got := requestScheme(r, netip.MustParseAddr(c.peer), proxies); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPeerAddr(t *testing.T) {
	cases := map[string]string{
		"192.0.2.5:443":          "192.0.2.5",
		"[2001:db8::1]:443":      "2001:db8::1",
		"[::ffff:10.0.0.1]:5000": "10.0.0.1",
		"192.0.2.5":              "192.0.2.5",
		"garbage":                "invalid IP",
	}
	for in, want := range cases {
		if got := peerAddr(in).String(); got != want {
			t.Errorf("peerAddr(%q) = %s, want %s", in, got, want)
		}
	}
}
