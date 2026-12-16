// Package http provides HTTP routing, middleware composition, and API handlers
// for the Gophermart loyalty service.
package http

import (
	"log/slog"
	stdhttp "net/http"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"

	"github.com/astre-ash/gophermart/internal/transport/http/middleware"
)

const defaultRequestTimeout = 10 * time.Second

// RouterDeps groups all HTTP-layer dependencies required to construct the root router.
type RouterDeps struct {
	Logger      *slog.Logger
	AuthService AuthService
	TokenParser middleware.TokenParser
}

// NewRouter builds and configures the root HTTP handler with global middlewares and routes.
func NewRouter(deps RouterDeps) stdhttp.Handler {
	r := chi.NewRouter()

	r.Use(middleware.RequestLogger(deps.Logger))
	r.Use(chimw.Recoverer)
	r.Use(middleware.Timeout(defaultRequestTimeout))
	r.Use(middleware.Gzip)

	r.Get("/health", func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(stdhttp.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	if deps.AuthService != nil {
		authHandler := NewAuthHandler(deps.AuthService, deps.Logger)
		r.Post("/api/user/register", authHandler.Register)
		r.Post("/api/user/login", authHandler.Login)
	}

	return r
}
