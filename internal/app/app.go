// Package app manages the lifecycle, dependency wiring, and graceful shutdown
// of the Gophermart service.
package app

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

	"github.com/astre-ash/gophermart/internal/config"
)

const (
	defaultReadHeaderTimeout = 5 * time.Second
	defaultReadTimeout       = 15 * time.Second
	defaultWriteTimeout      = 15 * time.Second
	defaultIdleTimeout       = 60 * time.Second
	defaultShutdownTimeout   = 10 * time.Second
)

// BackgroundRunner represents an asynchronous background task whose lifecycle
// is bound to the application context.
type BackgroundRunner interface {
	Run(ctx context.Context) error
}

// App encapsulates the HTTP server and background runners, coordinating startup and graceful shutdown.
type App struct {
	server          *http.Server
	log             *slog.Logger
	shutdownTimeout time.Duration
	runners         []BackgroundRunner
}

// New creates a configured App instance with optional background runners.
// If log is nil, log output is discarded. If handler is nil, http.NotFoundHandler() is used
// instead of the global http.DefaultServeMux.
func New(cfg config.Config, log *slog.Logger, handler http.Handler, runners ...BackgroundRunner) *App {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if handler == nil {
		handler = http.NotFoundHandler()
	}

	srv := &http.Server{
		Addr:              cfg.RunAddress,
		Handler:           handler,
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		ReadTimeout:       defaultReadTimeout,
		WriteTimeout:      defaultWriteTimeout,
		IdleTimeout:       defaultIdleTimeout,
	}

	var activeRunners []BackgroundRunner
	for _, r := range runners {
		if r != nil {
			activeRunners = append(activeRunners, r)
		}
	}

	return &App{
		server:          srv,
		log:             log,
		shutdownTimeout: defaultShutdownTimeout,
		runners:         activeRunners,
	}
}

// Run binds the configured TCP address and serves HTTP requests until ctx is canceled
// or a fatal server error occurs.
func (a *App) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.server.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", a.server.Addr, err)
	}
	return a.Serve(ctx, ln)
}

// Serve starts background runners and accepts HTTP connections on ln until ctx is canceled,
// then gracefully shuts down both the HTTP server and all background runners.
func (a *App) Serve(ctx context.Context, ln net.Listener) error {
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	var runnersWG sync.WaitGroup
	for _, r := range a.runners {
		runnersWG.Add(1)
		go func(runner BackgroundRunner) {
			defer runnersWG.Done()
			if err := runner.Run(runCtx); err != nil && !errors.Is(err, context.Canceled) {
				a.log.Error("background runner exited with error", slog.Any("error", err))
			}
		}(r)
	}

	errCh := make(chan error, 1)
	go func() {
		a.log.Info("starting HTTP server", slog.String("addr", ln.Addr().String()))
		if err := a.server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	var serveErr error
	select {
	case err := <-errCh:
		cancelRun()
		if err != nil {
			serveErr = fmt.Errorf("http server failed: %w", err)
		}
	case <-ctx.Done():
		a.log.Info("shutting down HTTP server")
		cancelRun()

		shutdownCtx, cancel := context.WithTimeout(context.Background(), a.shutdownTimeout)
		defer cancel()

		if err := a.server.Shutdown(shutdownCtx); err != nil {
			_ = a.server.Close()
			serveErr := <-errCh
			runnersWG.Wait()
			return errors.Join(fmt.Errorf("shutdown http server: %w", err), serveErr)
		}

		if err := <-errCh; err != nil {
			serveErr = fmt.Errorf("http server exit: %w", err)
		} else {
			a.log.Info("HTTP server stopped gracefully")
		}
	}

	runnersWG.Wait()
	return serveErr
}
