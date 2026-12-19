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
	Logger         *slog.Logger
	AuthService    AuthService
	OrderService   OrderService
	BalanceService BalanceService
	TokenParser    middleware.TokenParser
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

	r.Group(func(r chi.Router) {
		r.Use(middleware.Auth(deps.TokenParser))

		if deps.OrderService != nil {
			ordersHandler := NewOrdersHandler(deps.OrderService, deps.Logger)
			r.Post("/api/user/orders", ordersHandler.Upload)
			r.Get("/api/user/orders", ordersHandler.List)
		}

		if deps.BalanceService != nil {
			balanceHandler := NewBalanceHandler(deps.BalanceService, deps.Logger)
			r.Get("/api/user/balance", balanceHandler.GetBalance)
			r.Post("/api/user/balance/withdraw", balanceHandler.Withdraw)
			r.Get("/api/user/withdrawals", balanceHandler.ListWithdrawals)
		}
	})

	return r
}
