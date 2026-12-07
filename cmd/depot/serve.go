package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/cderici/depot/internal/auth"
	"github.com/cderici/depot/internal/clock"
	"github.com/cderici/depot/internal/config"
	"github.com/cderici/depot/internal/items"
	"github.com/cderici/depot/internal/server"
	"github.com/cderici/depot/web"
)

const (
	// pruneEvery is how often expired sessions, spent enrollments and old
	// audit rows are deleted.
	pruneEvery = time.Hour
	// shutdownTimeout is how long a stopping server waits for requests in
	// progress.
	shutdownTimeout = 20 * time.Second
)

// newHTTPServer returns the HTTP server for h. The photo upload handler
// moves its own connection's deadlines past ReadTimeout and WriteTimeout.
func newHTTPServer(h http.Handler, log *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
}

// serveCmd runs "depot serve": it opens the database, applying its
// migrations, and answers requests on DEPOT_LISTEN until ctx ends. Logs go
// to stderr as JSON lines.
func serveCmd(ctx context.Context, getenv func(string) string, stderr io.Writer) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(stderr, nil))
	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	authSvc, err := auth.New(st.Auth(), clock.Real{}, auth.DefaultConfig(cfg.RPID, cfg.Origin, cfg.Title))
	if err != nil {
		return err
	}
	h := server.New(server.Deps{
		Origin:         cfg.Origin,
		Title:          cfg.Title,
		TrustedProxies: cfg.TrustedProxies,
		MaxPhotoBytes:  cfg.MaxPhotoBytes,
		Assets:         web.Files,
		Ready:          st.Ping,
		Auth:           authSvc,
		Items:          items.NewService(st, clock.Real{}),
		Clock:          clock.Real{},
		Log:            log,
	})
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	return serve(ctx, ln, h, authSvc.Prune, pruneEvery, log)
}

// serve answers requests on ln until ctx ends. Then it stops accepting
// connections and waits up to shutdownTimeout for the requests in
// progress, closing the rest. It runs prune at the start and then every
// interval while it serves, and returns only after a running prune ends.
func serve(ctx context.Context, ln net.Listener, h http.Handler, prune func(context.Context) error, every time.Duration, log *slog.Logger) error {
	srv := newHTTPServer(h, log)
	pruneCtx, stopPrune := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { pruneLoop(pruneCtx, prune, every, log) })
	defer func() {
		stopPrune()
		wg.Wait()
	}()

	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	log.Info("listening", "addr", ln.Addr().String())
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	log.Info("stopping")
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		srv.Close()
		<-served
		return fmt.Errorf("stopping: %w", err)
	}
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// pruneLoop calls prune at once and then every interval until ctx ends.
// A failure is logged, and the next run tries again.
func pruneLoop(ctx context.Context, prune func(context.Context) error, every time.Duration, log *slog.Logger) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := prune(ctx); err != nil && ctx.Err() == nil {
			log.Error("pruning failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
