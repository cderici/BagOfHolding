// Package config reads Depot's settings from environment variables and
// validates them.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Config holds every validated setting.
type Config struct {
	// Origin is the normalized external origin from DEPOT_PUBLIC_URL:
	// lowercase scheme and host, no default port, no path.
	Origin string
	// RPID is the WebAuthn relying party ID: the host name of Origin.
	RPID string
	// DatabaseURLFile is the absolute path of the file that holds the
	// postgres:// URL.
	DatabaseURLFile string
	// Title is the name shown in the app and its manifest.
	Title          string
	Listen         string
	TrustedProxies []netip.Prefix
	MaxPhotoBytes  int64
}

// MaxTitleLen is the most characters DEPOT_TITLE may have.
const MaxTitleLen = 60

// maxPhotoBytes caps DEPOT_MAX_PHOTO_BYTES. The server holds an upload in
// memory; a photo the browser shrank to 2048 px is a few hundred KB.
const maxPhotoBytes = 64 << 20

// Load reads the settings through getenv (os.Getenv in production).
// The returned error names every variable at fault.
func Load(getenv func(string) string) (Config, error) {
	var c Config
	var errs []error
	fail := func(name string, err error) {
		errs = append(errs, fmt.Errorf("%s: %w", name, err))
	}
	get := func(name, def string) string {
		if v := getenv(name); v != "" {
			return v
		}
		return def
	}

	if origin, rpid, err := parsePublicURL(getenv("DEPOT_PUBLIC_URL")); err != nil {
		fail("DEPOT_PUBLIC_URL", err)
	} else {
		c.Origin, c.RPID = origin, rpid
	}

	if f := getenv("DEPOT_DATABASE_URL_FILE"); f == "" {
		fail("DEPOT_DATABASE_URL_FILE", errors.New("required"))
	} else if abs, err := filepath.Abs(f); err != nil {
		fail("DEPOT_DATABASE_URL_FILE", err)
	} else {
		c.DatabaseURLFile = abs
	}

	var err error
	if c.Title, err = parseTitle(get("DEPOT_TITLE", "Depot")); err != nil {
		fail("DEPOT_TITLE", err)
	}

	c.Listen = get("DEPOT_LISTEN", ":8080")
	if err := checkListen(c.Listen); err != nil {
		fail("DEPOT_LISTEN", err)
	}

	if c.TrustedProxies, err = parsePrefixes(getenv("DEPOT_TRUSTED_PROXIES")); err != nil {
		fail("DEPOT_TRUSTED_PROXIES", err)
	}

	if n, err := positiveInt(get("DEPOT_MAX_PHOTO_BYTES", "8388608")); err != nil {
		fail("DEPOT_MAX_PHOTO_BYTES", err)
	} else if n > maxPhotoBytes {
		fail("DEPOT_MAX_PHOTO_BYTES", fmt.Errorf("must be at most %d", maxPhotoBytes))
	} else {
		c.MaxPhotoBytes = int64(n)
	}

	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return c, nil
}

// maxURLFileBytes bounds the database URL file.
const maxURLFileBytes = 64 << 10

// ReadDatabaseURL reads the postgres:// URL from path: one line, with
// surrounding whitespace removed. Errors never contain the file's
// contents, because the URL may hold a password.
func ReadDatabaseURL(path string) (string, error) {
	fail := func(err error) (string, error) {
		return "", fmt.Errorf("DEPOT_DATABASE_URL_FILE: %w", err)
	}
	f, err := os.Open(path)
	if err != nil {
		return fail(err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxURLFileBytes+1))
	if err != nil {
		return fail(err)
	}
	if len(data) > maxURLFileBytes {
		return fail(fmt.Errorf("the file is larger than %d bytes", maxURLFileBytes))
	}
	s := string(bytes.TrimSpace(data))
	switch {
	case s == "":
		return fail(errors.New("the file is empty"))
	case strings.ContainsAny(s, "\r\n"):
		return fail(errors.New("the file must hold one line"))
	case !strings.HasPrefix(s, "postgres://") && !strings.HasPrefix(s, "postgresql://"):
		return fail(errors.New("the URL must start with postgres:// or postgresql://"))
	case !unambiguous(s):
		return fail(errors.New(`the URL can't be read; write special characters with percent-encoding, such as %40 for "@"`))
	}
	return s, nil
}

// unambiguous reports whether net/url parses s and s has at most one
// "@", which ends the user name and password, before any "/", "?" or
// "#". pgx looks for the "@" up to the first "/" and net/url takes the
// last "@" before the path, so with another "@" they read different
// hosts, and pgx would name a part of the password as the host or the
// database in a connection error.
func unambiguous(s string) bool {
	if _, err := url.Parse(s); err != nil {
		return false
	}
	_, rest, _ := strings.Cut(s, "://")
	at := strings.IndexByte(rest, '@')
	return at < 0 || (strings.Count(rest, "@") == 1 && !strings.ContainsAny(rest[:at], "/?#"))
}

func parseTitle(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", errors.New("must be valid UTF-8")
	}
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return "", errors.New("must not be empty")
	case strings.ContainsFunc(s, unicode.IsControl):
		return "", errors.New("must not contain control characters")
	case utf8.RuneCountInString(s) > MaxTitleLen:
		return "", fmt.Errorf("must be at most %d characters", MaxTitleLen)
	}
	return s, nil
}

// parsePublicURL returns the origin and the WebAuthn RP ID of s.
// Passkeys need a domain name as host, so IP literals are rejected; http
// is allowed only for localhost, which browsers treat as secure.
func parsePublicURL(s string) (origin, rpid string, err error) {
	if s == "" {
		return "", "", errors.New("required")
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", "", err
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	switch {
	case host == "":
		return "", "", errors.New("missing host")
	case u.User != nil:
		return "", "", errors.New("must not contain user info")
	case u.Path != "" && u.Path != "/":
		return "", "", errors.New("must not contain a path")
	case u.RawQuery != "" || u.ForceQuery:
		return "", "", errors.New("must not contain a query")
	case u.Fragment != "":
		return "", "", errors.New("must not contain a fragment")
	case scheme != "https" && scheme != "http":
		return "", "", fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
	if strings.HasSuffix(host, ".") {
		return "", "", errors.New("host must not end with a dot")
	}
	if _, err := netip.ParseAddr(host); err == nil || endsInNumber(host) {
		return "", "", errors.New("host must be a domain name, not an IP address (passkeys require one)")
	}
	for _, r := range host {
		if r > 127 {
			return "", "", errors.New("host must be ASCII; use the punycode form (xn--...)")
		}
	}
	if scheme == "http" && host != "localhost" {
		return "", "", errors.New("http is allowed only for localhost")
	}
	hostport := host
	if p := u.Port(); p != "" {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil || n == 0 {
			return "", "", fmt.Errorf("invalid port %q", p)
		}
		if !(scheme == "https" && n == 443) && !(scheme == "http" && n == 80) {
			hostport += ":" + strconv.FormatUint(n, 10)
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return "", "", errors.New("empty port")
	}
	return scheme + "://" + hostport, host, nil
}

// endsInNumber reports whether the last label of host is a number to the
// URL standard: all decimal digits, or "0x" followed by hexadecimal
// digits only. Browsers parse such a host as an IPv4 address or reject
// it. host is lowercase and has no trailing dot.
func endsInNumber(host string) bool {
	last := host[strings.LastIndexByte(host, '.')+1:]
	digits := "0123456789"
	if hex, ok := strings.CutPrefix(last, "0x"); ok {
		last, digits = hex, "0123456789abcdef"
	} else if last == "" {
		return false
	}
	return strings.Trim(last, digits) == ""
}

// checkListen accepts host:port with a numeric port from 0 to 65535 (0
// picks a free port).
func checkListen(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return fmt.Errorf("invalid port %q", port)
	}
	return nil
}

func parsePrefixes(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		p, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, err
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

func positiveInt(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, err
	}
	if n <= 0 {
		return 0, errors.New("must be positive")
	}
	return n, nil
}
