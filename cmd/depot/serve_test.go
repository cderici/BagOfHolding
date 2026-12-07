package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// syncBuffer is a bytes.Buffer that the server's goroutines may write to
// while the test reads it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

var discard = slog.New(slog.DiscardHandler)

// startServe runs serve in the background and returns its stop function,
// which cancels the context and returns serve's error.
func startServe(t *testing.T, ln net.Listener, h http.Handler, prune func(context.Context) error, every time.Duration, log *slog.Logger) func() error {
	t.Helper()
	c, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- serve(c, ln, h, prune, every, log) }()
	var once sync.Once
	var err error
	stop := func() error {
		once.Do(func() {
			cancel()
			select {
			case err = <-done:
			case <-time.After(30 * time.Second):
				t.Fatal("serve didn't return")
			}
		})
		return err
	}
	t.Cleanup(func() { _ = stop() })
	return stop
}

func waitFor(t *testing.T, c <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(10 * time.Second):
		t.Fatalf("no %s within 10 seconds", what)
	}
}

func TestPruneAtStartAndOnEachTick(t *testing.T) {
	calls := make(chan struct{}, 100)
	prune := func(context.Context) error { calls <- struct{}{}; return nil }

	stop := startServe(t, listen(t), http.NotFoundHandler(), prune, time.Hour, discard)
	waitFor(t, calls, "prune at start")
	time.Sleep(50 * time.Millisecond)
	if err := stop(); err != nil || len(calls) != 0 {
		t.Errorf("stop %v; %d more prunes before the first tick", err, len(calls))
	}

	stop = startServe(t, listen(t), http.NotFoundHandler(), prune, 5*time.Millisecond, discard)
	for i := range 3 {
		waitFor(t, calls, "prune "+string(rune('1'+i)))
	}
	if err := stop(); err != nil {
		t.Error(err)
	}
}

func TestFailingPruneIsLoggedAndRetried(t *testing.T) {
	var n atomic.Int32
	calls := make(chan struct{}, 100)
	prune := func(context.Context) error {
		defer func() { calls <- struct{}{} }()
		if n.Add(1) == 1 {
			return errors.New("database gone")
		}
		return nil
	}
	var logs syncBuffer
	stop := startServe(t, listen(t), http.NotFoundHandler(), prune, 5*time.Millisecond, slog.New(slog.NewJSONHandler(&logs, nil)))
	waitFor(t, calls, "first prune")
	waitFor(t, calls, "second prune")
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(logs.String(), `"msg":"pruning failed","err":"database gone"`); got != 1 {
		t.Errorf("%d failure lines in %s", got, logs.String())
	}
}

// TestStopWaitsForRequests checks that a stopping server lets a request
// in progress finish, and that no prune runs after serve returns.
func TestStopWaitsForRequests(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		_, _ = io.WriteString(w, "done")
	})
	var prunes atomic.Int32
	prune := func(context.Context) error { prunes.Add(1); return nil }
	ln := listen(t)
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- serve(c, ln, h, prune, 2*time.Millisecond, discard) }()

	type answer struct {
		status int
		body   string
		err    error
	}
	got := make(chan answer, 1)
	go func() {
		res, err := http.Get("http://" + ln.Addr().String() + "/")
		if err != nil {
			got <- answer{err: err}
			return
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		got <- answer{res.StatusCode, string(b), err}
	}()
	waitFor(t, started, "request")
	cancel()
	select {
	case err := <-served:
		t.Fatalf("serve returned before the request finished: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if a := <-got; a.err != nil || a.status != 200 || a.body != "done" {
		t.Errorf("request: %+v", a)
	}
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve didn't return")
	}
	after := prunes.Load()
	time.Sleep(30 * time.Millisecond)
	if prunes.Load() != after || after < 1 {
		t.Errorf("prunes: %d when serve returned, %d later", after, prunes.Load())
	}
}

func TestHTTPServerSettings(t *testing.T) {
	s := newHTTPServer(http.NotFoundHandler(), discard)
	if s.ReadHeaderTimeout != 10*time.Second || s.ReadTimeout != 60*time.Second || s.WriteTimeout != 60*time.Second ||
		s.IdleTimeout != 120*time.Second || s.MaxHeaderBytes != 64<<10 {
		t.Errorf("%+v", s)
	}
}

func TestServeWithoutConfiguration(t *testing.T) {
	code, out, errOut := runCmd(map[string]string{}, "", "serve")
	if code != 1 || out != "" || !strings.HasPrefix(errOut, "depot: DEPOT_PUBLIC_URL") {
		t.Errorf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// TestServe runs "depot serve" on the test database and checks the pages
// it answers, the start-up prune and a clean stop.
func TestServe(t *testing.T) {
	env := testEnv(t)
	env["DEPOT_PUBLIC_URL"] = "http://localhost:8080"
	env["DEPOT_LISTEN"] = "127.0.0.1:0"
	env["DEPOT_TITLE"] = `Ada's "Depot"`

	// The schema exists once the store has migrated; an audit row older
	// than 90 days must be gone after the start.
	if code, _, errOut := runCmd(env, "", "admin", "passkey", "list"); code != 0 {
		t.Fatalf("migrate: %s", errOut)
	}
	conn, err := pgx.Connect(ctx, databaseURL(t, env))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `INSERT INTO audit_log (ts, event, ip) VALUES (now() - interval '91 days', 'old', '-'), (now() - interval '89 days', 'recent', '-')`); err != nil {
		t.Fatal(err)
	}

	c, cancel := context.WithCancel(ctx)
	defer cancel()
	var logs syncBuffer
	exited := make(chan int, 1)
	go func() { exited <- run(c, []string{"serve"}, getenv(env), strings.NewReader(""), io.Discard, &logs) }()

	var addr string
	deadline := time.Now().Add(20 * time.Second)
	for addr == "" && time.Now().Before(deadline) {
		for _, line := range strings.Split(logs.String(), "\n") {
			var l struct{ Msg, Addr string }
			if json.Unmarshal([]byte(line), &l) == nil && l.Msg == "listening" {
				addr = l.Addr
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if addr == "" {
		t.Fatalf("no address logged: %s", logs.String())
	}
	get := func(path string) (int, string, string) {
		t.Helper()
		res, err := http.Get("http://" + addr + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, res.Header.Get("Content-Type"), string(b)
	}
	for _, c := range []struct{ path, contentType, part string }{
		{"/healthz", "", ""},
		{"/readyz", "", ""},
		{"/", "text/html; charset=utf-8", "<title>Ada&#39;s &#34;Depot&#34;</title>"},
		{"/app.js", "text/javascript; charset=utf-8", "/api/items"},
		{"/manifest.webmanifest", "application/manifest+json", `"name":"Ada's \"Depot\""`},
	} {
		status, ct, body := get(c.path)
		if status != 200 || (c.contentType != "" && ct != c.contentType) || !strings.Contains(body, c.part) {
			t.Errorf("%s: %d %q %.200q", c.path, status, ct, body)
		}
	}
	// The first prune runs next to the server; wait for it, up to 10 seconds.
	var events []string
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		rows, err := conn.Query(ctx, `SELECT event FROM audit_log ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		if events, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			t.Fatal(err)
		}
		if slices.Equal(events, []string{"recent"}) || time.Now().After(deadline) {
			break
		}
	}
	if !slices.Equal(events, []string{"recent"}) {
		t.Errorf("audit rows after the start: %q", events)
	}

	cancel()
	select {
	case code := <-exited:
		if code != 0 || !strings.Contains(logs.String(), `"msg":"stopping"`) {
			t.Errorf("exit %d: %s", code, logs.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("serve didn't stop")
	}
}
