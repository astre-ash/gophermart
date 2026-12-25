// Package http provides HTTP routing, middleware composition, and API handlers
// for the Gophermart loyalty service.
package http

import (
	"errors"
	"fmt"
	"log/slog"
	stdhttp "net/http"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"

	"github.com/astre-ash/gophermart/internal/transport/http/middleware"
)

const defaultRequestTimeout = 10 * time.Second

// ErrNilDependency is returned when a required HTTP layer dependency is nil.
var ErrNilDependency = errors.New("http dependency cannot be nil")

// RouterDeps groups all HTTP-layer dependencies required to construct the root router.
type RouterDeps struct {
	Logger         *slog.Logger
	AuthService    AuthService
	OrderService   OrderService
	BalanceService BalanceService
	TokenParser    middleware.TokenParser
	TokenTTL       time.Duration
	CookieSecure   bool
}

// NewRouter builds and configures the root HTTP handler with global middlewares and routes.
// It returns ErrNilDependency if any required dependency in deps is nil, or ErrInvalidConfig
// if configuration parameters such as TokenTTL are invalid.
func NewRouter(deps RouterDeps) (stdhttp.Handler, error) {
	if err := validateRouterDeps(deps); err != nil {
		return nil, err
	}

	logMW, err := middleware.RequestLogger(deps.Logger)
	if err != nil {
		return nil, fmt.Errorf("init request logger middleware: %w", err)
	}

	authMW, err := middleware.Auth(deps.TokenParser)
	if err != nil {
		return nil, fmt.Errorf("init auth middleware: %w", err)
	}

	authHandler, err := NewAuthHandler(deps.AuthService, deps.Logger, AuthCookieConfig{
		TokenTTL: deps.TokenTTL,
		Secure:   deps.CookieSecure,
	})
	if err != nil {
		return nil, fmt.Errorf("init auth handler: %w", err)
	}

	ordersHandler, err := NewOrdersHandler(deps.OrderService, deps.Logger)
	if err != nil {
		return nil, fmt.Errorf("init orders handler: %w", err)
	}

	balanceHandler, err := NewBalanceHandler(deps.BalanceService, deps.Logger)
	if err != nil {
		return nil, fmt.Errorf("init balance handler: %w", err)
	}

	r := chi.NewRouter()

	r.Use(logMW)
	r.Use(chimw.Recoverer)
	r.Use(middleware.Timeout(defaultRequestTimeout))
	r.Use(middleware.Gzip)

	r.Get("/health", func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(stdhttp.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	r.Post("/api/user/register", authHandler.Register)
	r.Post("/api/user/login", authHandler.Login)

	r.Group(func(r chi.Router) {
		r.Use(authMW)

		r.Post("/api/user/orders", ordersHandler.Upload)
		r.Get("/api/user/orders", ordersHandler.List)

		r.Get("/api/user/balance", balanceHandler.GetBalance)
		r.Post("/api/user/balance/withdraw", balanceHandler.Withdraw)
		r.Get("/api/user/withdrawals", balanceHandler.ListWithdrawals)
	})

	return r, nil
}

func validateRouterDeps(deps RouterDeps) error {
	switch {
	case deps.Logger == nil:
		return fmt.Errorf("%w: logger", ErrNilDependency)

	case deps.TokenParser == nil:
		return fmt.Errorf("%w: token parser", ErrNilDependency)

	case deps.AuthService == nil:
		return fmt.Errorf("%w: auth service", ErrNilDependency)

	case deps.OrderService == nil:
		return fmt.Errorf("%w: order service", ErrNilDependency)

	case deps.BalanceService == nil:
		return fmt.Errorf("%w: balance service", ErrNilDependency)

	case deps.TokenTTL <= 0:
		return fmt.Errorf("%w: token TTL must be positive", ErrInvalidConfig)

	default:
		return nil
	}
}
