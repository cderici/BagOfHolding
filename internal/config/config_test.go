package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func base() map[string]string {
	return map[string]string{
		"DEPOT_PUBLIC_URL":        "https://depot.example.org",
		"DEPOT_DATABASE_URL_FILE": "/run/secrets/depot_db",
	}
}

func TestDefaults(t *testing.T) {
	c, err := Load(env(base()))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Origin:          "https://depot.example.org",
		RPID:            "depot.example.org",
		DatabaseURLFile: "/run/secrets/depot_db",
		Title:           "Depot",
		Listen:          ":8080",
		MaxPhotoBytes:   8 << 20,
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("Load = %+v\nwant %+v", c, want)
	}
}

func TestExplicitValues(t *testing.T) {
	m := base()
	m["DEPOT_TITLE"] = "  Our Depot  "
	m["DEPOT_LISTEN"] = "127.0.0.1:9000"
	m["DEPOT_TRUSTED_PROXIES"] = "192.0.2.1/32, 10.1.2.3/8,fd00::1/64"
	m["DEPOT_MAX_PHOTO_BYTES"] = "67108864"
	c, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Origin:          "https://depot.example.org",
		RPID:            "depot.example.org",
		DatabaseURLFile: "/run/secrets/depot_db",
		Title:           "Our Depot",
		Listen:          "127.0.0.1:9000",
		TrustedProxies: []netip.Prefix{
			netip.MustParsePrefix("192.0.2.1/32"),
			netip.MustParsePrefix("10.0.0.0/8"),
			netip.MustParsePrefix("fd00::/64"),
		},
		MaxPhotoBytes: 64 << 20,
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("Load = %+v\nwant %+v", c, want)
	}
}

func TestRelativeDatabaseURLFile(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	m := base()
	m["DEPOT_DATABASE_URL_FILE"] = "secrets/db"
	c, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if c.DatabaseURLFile != filepath.Join(wd, "secrets/db") {
		t.Fatalf("DatabaseURLFile = %q", c.DatabaseURLFile)
	}
}

func TestPublicURLNormalization(t *testing.T) {
	cases := map[string]struct{ origin, rpid string }{
		"https://depot.example.org":       {"https://depot.example.org", "depot.example.org"},
		"https://depot.example.org/":      {"https://depot.example.org", "depot.example.org"},
		"HTTPS://Depot.Example.ORG":       {"https://depot.example.org", "depot.example.org"},
		"https://depot.example.org:443":   {"https://depot.example.org", "depot.example.org"},
		"https://depot.example.org:0443":  {"https://depot.example.org", "depot.example.org"},
		"https://depot.example.org:8443/": {"https://depot.example.org:8443", "depot.example.org"},
		"https://xn--bcher-kva.example":   {"https://xn--bcher-kva.example", "xn--bcher-kva.example"},
		"http://localhost:8080":           {"http://localhost:8080", "localhost"},
		"http://localhost:80":             {"http://localhost", "localhost"},
		"http://LOCALHOST":                {"http://localhost", "localhost"},
		"https://123.example":             {"https://123.example", "123.example"},
		"https://depot.0xide":             {"https://depot.0xide", "depot.0xide"},
	}
	for in, want := range cases {
		m := base()
		m["DEPOT_PUBLIC_URL"] = in
		c, err := Load(env(m))
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if c.Origin != want.origin || c.RPID != want.rpid {
			t.Errorf("%q: origin %q rpid %q, want %q %q", in, c.Origin, c.RPID, want.origin, want.rpid)
		}
	}
}

func TestInvalidValues(t *testing.T) {
	const ipHost = "DEPOT_PUBLIC_URL: host must be a domain name, not an IP address (passkeys require one)"
	cases := []struct{ name, value, wantErr string }{
		{"DEPOT_PUBLIC_URL", "", "DEPOT_PUBLIC_URL: required"},
		{"DEPOT_PUBLIC_URL", "https://depot.example.org/app", "DEPOT_PUBLIC_URL: must not contain a path"},
		{"DEPOT_PUBLIC_URL", "https://depot.example.org/?a=b", "DEPOT_PUBLIC_URL: must not contain a query"},
		{"DEPOT_PUBLIC_URL", "https://depot.example.org/#x", "DEPOT_PUBLIC_URL: must not contain a fragment"},
		{"DEPOT_PUBLIC_URL", "https://u:p@depot.example.org", "DEPOT_PUBLIC_URL: must not contain user info"},
		{"DEPOT_PUBLIC_URL", "http://depot.example.org", "DEPOT_PUBLIC_URL: http is allowed only for localhost"},
		{"DEPOT_PUBLIC_URL", "ftp://depot.example.org", `DEPOT_PUBLIC_URL: unsupported scheme "ftp"`},
		{"DEPOT_PUBLIC_URL", "depot.example.org", "DEPOT_PUBLIC_URL: missing host"},
		{"DEPOT_PUBLIC_URL", "http://127.0.0.1:8080", ipHost},
		{"DEPOT_PUBLIC_URL", "https://[::1]", ipHost},
		{"DEPOT_PUBLIC_URL", "https://127.1", ipHost},
		{"DEPOT_PUBLIC_URL", "https://0x7f.0.0.1", ipHost},
		{"DEPOT_PUBLIC_URL", "https://foo.123", ipHost},
		{"DEPOT_PUBLIC_URL", "https://foo.0x1f", ipHost},
		{"DEPOT_PUBLIC_URL", "https://foo.0x", ipHost},
		{"DEPOT_PUBLIC_URL", "https://depot.example.org.", "DEPOT_PUBLIC_URL: host must not end with a dot"},
		{"DEPOT_PUBLIC_URL", "https://bücher.example", "DEPOT_PUBLIC_URL: host must be ASCII; use the punycode form (xn--...)"},
		{"DEPOT_PUBLIC_URL", "https://depot.example.org:99999", `DEPOT_PUBLIC_URL: invalid port "99999"`},
		{"DEPOT_PUBLIC_URL", "https://depot.example.org:0", `DEPOT_PUBLIC_URL: invalid port "0"`},
		{"DEPOT_PUBLIC_URL", "https://depot.example.org:", "DEPOT_PUBLIC_URL: empty port"},
		{"DEPOT_DATABASE_URL_FILE", "", "DEPOT_DATABASE_URL_FILE: required"},
		{"DEPOT_TITLE", "   ", "DEPOT_TITLE: must not be empty"},
		{"DEPOT_TITLE", "Our\nDepot", "DEPOT_TITLE: must not contain control characters"},
		{"DEPOT_TITLE", "\xff", "DEPOT_TITLE: must be valid UTF-8"},
		{"DEPOT_TITLE", strings.Repeat("ö", 61), "DEPOT_TITLE: must be at most 60 characters"},
		{"DEPOT_LISTEN", "8080", "DEPOT_LISTEN: address 8080: missing port in address"},
		{"DEPOT_LISTEN", ":99999", `DEPOT_LISTEN: invalid port "99999"`},
		{"DEPOT_LISTEN", "127.0.0.1:", `DEPOT_LISTEN: invalid port ""`},
		{"DEPOT_TRUSTED_PROXIES", "192.0.2.1", `DEPOT_TRUSTED_PROXIES: netip.ParsePrefix("192.0.2.1"): no '/'`},
		{"DEPOT_MAX_PHOTO_BYTES", "0", "DEPOT_MAX_PHOTO_BYTES: must be positive"},
		{"DEPOT_MAX_PHOTO_BYTES", "67108865", "DEPOT_MAX_PHOTO_BYTES: must be at most 67108864"},
		{"DEPOT_MAX_PHOTO_BYTES", "8M", `DEPOT_MAX_PHOTO_BYTES: strconv.Atoi: parsing "8M": invalid syntax`},
	}
	for _, tc := range cases {
		m := base()
		m[tc.name] = tc.value
		_, err := Load(env(m))
		if err == nil || err.Error() != tc.wantErr {
			t.Errorf("%s=%q: error %v, want %q", tc.name, tc.value, err, tc.wantErr)
		}
	}
}

func TestSeveralErrorsAreAllReported(t *testing.T) {
	_, err := Load(env(map[string]string{"DEPOT_MAX_PHOTO_BYTES": "0"}))
	if err == nil {
		t.Fatal("want error")
	}
	want := "DEPOT_PUBLIC_URL: required\nDEPOT_DATABASE_URL_FILE: required\nDEPOT_MAX_PHOTO_BYTES: must be positive"
	if err.Error() != want {
		t.Fatalf("error %q, want %q", err, want)
	}
}

const unreadable = `DEPOT_DATABASE_URL_FILE: the URL can't be read; write special characters with percent-encoding, such as %40 for "@"`

func TestReadDatabaseURL(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ok := []struct{ content, want string }{
		{"postgres://depot:s3cret@db.example.org/depot?sslmode=verify-full\n", "postgres://depot:s3cret@db.example.org/depot?sslmode=verify-full"},
		{"  postgresql://localhost/depot  ", "postgresql://localhost/depot"},
		{"postgres://depot:p%40ss%2Fw%23rd%3F@db.example.org/depot", "postgres://depot:p%40ss%2Fw%23rd%3F@db.example.org/depot"},
		{"postgres://depot:pw@h1,h2:5433/depot", "postgres://depot:pw@h1,h2:5433/depot"},
		{"postgres://depot:pw@[::1]:5432/depot", "postgres://depot:pw@[::1]:5432/depot"},
		{"postgres://depot@db.example.org/depot?password=x%40y", "postgres://depot@db.example.org/depot?password=x%40y"},
	}
	for i, c := range ok {
		got, err := ReadDatabaseURL(write("ok"+string(rune('0'+i)), c.content))
		if err != nil || got != c.want {
			t.Errorf("ReadDatabaseURL(%q) = %q, %v", c.content, got, err)
		}
	}
	bad := []struct{ content, want string }{
		{"", "DEPOT_DATABASE_URL_FILE: the file is empty"},
		{"mysql://user:s3cret@host/db", "DEPOT_DATABASE_URL_FILE: the URL must start with postgres:// or postgresql://"},
		{"postgres://a\nb", "DEPOT_DATABASE_URL_FILE: the file must hold one line"},
		{strings.Repeat("x", 70000), "DEPOT_DATABASE_URL_FILE: the file is larger than 65536 bytes"},
		// pgx splits the first URL at its first "@" and would name
		// "tpw@db.example.org" as the host in a connection error; in the
		// next two it would name "tpw" as the host and a database
		// "s3cret@db.example.org/depot".
		{"postgres://depot:s3cr@tpw@db.example.org/depot", unreadable},
		{"postgres://db.example.org:1?user=depot&password=s3cr@tpw", unreadable},
		{"postgres://depot:2024/s3cret@db.example.org/depot", unreadable},
		{"postgres://depot@db.example.org/depot?password=s3cr@tpw", unreadable},
		{"postgres://depot:s3cr/tpw@db.example.org/depot", unreadable},
		{"postgres://depot:s3cr#tpw@db.example.org/depot", unreadable},
		{"postgres://depot:s3cr?tpw@db.example.org/depot", unreadable},
		{"postgres://depot:s3cr]tpw@db.example.org/depot", unreadable},
		{"postgres://depot:s3cr%zztpw@db.example.org/depot", unreadable},
	}
	for i, c := range bad {
		_, err := ReadDatabaseURL(write("bad"+string(rune('0'+i)), c.content))
		if err == nil || err.Error() != c.want {
			t.Errorf("content %.20q: error %v, want %q", c.content, err, c.want)
		}
		if err != nil && (strings.Contains(err.Error(), "s3cr") || strings.Contains(err.Error(), "tpw")) {
			t.Errorf("error reveals the password: %v", err)
		}
	}
	missing := filepath.Join(dir, "missing")
	if _, err := ReadDatabaseURL(missing); err == nil || !strings.HasPrefix(err.Error(), "DEPOT_DATABASE_URL_FILE: open ") {
		t.Errorf("missing file: %v", err)
	}
}
