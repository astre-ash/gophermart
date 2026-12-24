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
// Returning a non-nil error while ctx is still active is treated as a fatal
// failure that triggers graceful shutdown of the application.
// Transient errors must be handled and retried internally by the implementation.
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

// Run binds the configured TCP address and serves HTTP requests until ctx is canceled,
// a fatal server error occurs, or a background runner returns a fatal error.
func (a *App) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.server.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", a.server.Addr, err)
	}
	return a.Serve(ctx, ln)
}

// Serve starts background runners and accepts HTTP connections on ln until ctx is canceled,
// the HTTP server fails, or a background runner returns a fatal error.
// On termination, it cancels all remaining background runners, gracefully shuts down the
// HTTP server, waits for all goroutines to exit, and returns any joined errors.
func (a *App) Serve(ctx context.Context, ln net.Listener) error {
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	runnerErrCh := make(chan error, len(a.runners))
	var runnersWG sync.WaitGroup
	for _, r := range a.runners {
		runnersWG.Go(func() {
			if err := r.Run(runCtx); err != nil && !isExpectedStopErr(runCtx, err) {
				runnerErrCh <- fmt.Errorf("background runner failed: %w", err)
			}
		})
	}

	serverErrCh := make(chan error, 1)
	go func() {
		a.log.Info("starting HTTP server", slog.String("addr", ln.Addr().String()))
		if err := a.server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErrCh <- fmt.Errorf("http server failed: %w", err)
			return
		}
		serverErrCh <- nil
	}()

	var errs []error
	shutdownHTTP := false

	select {
	case err := <-serverErrCh:
		if err != nil {
			errs = append(errs, err)
		}
		cancelRun()
	case err := <-runnerErrCh:
		a.log.Info("shutting down HTTP server", slog.String("reason", "background runner failed"))
		errs = append(errs, err)

		shutdownHTTP = true
		cancelRun()

	case <-ctx.Done():
		a.log.Info("shutting down HTTP server")

		shutdownHTTP = true
		cancelRun()
	}

	if shutdownHTTP {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), a.shutdownTimeout)
		defer cancel()

		var shutdownErr error
		if err := a.server.Shutdown(shutdownCtx); err != nil {
			_ = a.server.Close()

			shutdownErr = fmt.Errorf("shutdown http server: %w", err)
			errs = append(errs, shutdownErr)
		}

		srvErr := <-serverErrCh
		if srvErr != nil {
			errs = append(errs, srvErr)
		}

		if shutdownErr == nil && srvErr == nil {
			a.log.Info("HTTP server stopped gracefully")
		}
	}

	runnersWG.Wait()
	close(runnerErrCh)
	for err := range runnerErrCh {
		errs = append(errs, err)
	}

	return errors.Join(errs...)
}

func isExpectedStopErr(ctx context.Context, err error) bool {
	if ctx.Err() == nil {
		return false
	}
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
