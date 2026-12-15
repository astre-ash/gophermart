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

// App encapsulates the HTTP server and coordinates service startup and graceful shutdown.
type App struct {
	server          *http.Server
	log             *slog.Logger
	shutdownTimeout time.Duration
}

// New creates a configured App instance.
// If log is nil, log output is discarded. If handler is nil, http.NotFoundHandler() is used
// instead of the global http.DefaultServeMux.
func New(cfg config.Config, log *slog.Logger, handler http.Handler) *App {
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

	return &App{
		server:          srv,
		log:             log,
		shutdownTimeout: defaultShutdownTimeout,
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

// Serve accepts incoming HTTP connections on ln until ctx is canceled,
// then performs a graceful shutdown.
func (a *App) Serve(ctx context.Context, ln net.Listener) error {
	errCh := make(chan error, 1)

	go func() {
		a.log.Info("starting HTTP server", slog.String("addr", ln.Addr().String()))
		if err := a.server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		if err != nil {
			return fmt.Errorf("http server failed: %w", err)
		}
		return nil

	case <-ctx.Done():
		a.log.Info("shutting down HTTP server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), a.shutdownTimeout)
		defer cancel()

		if err := a.server.Shutdown(shutdownCtx); err != nil {
			_ = a.server.Close()
			<-errCh
			return fmt.Errorf("shutdown http server: %w", err)
		}

		if err := <-errCh; err != nil {
			return fmt.Errorf("http server exit: %w", err)
		}

		a.log.Info("HTTP server stopped gracefully")

		return nil
	}
}
