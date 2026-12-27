package http_test

import (
	"compress/gzip"
	"context"
	"io"
	"log/slog"
	stdhttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/astre-ash/gophermart/internal/domain"
	httpapi "github.com/astre-ash/gophermart/internal/transport/http"
	"github.com/astre-ash/gophermart/internal/transport/http/middleware"
)

type stubRouterTokenParser struct{}

func (s *stubRouterTokenParser) Parse(token string) (int64, error) {
	if token == "valid-token" {
		return 11, nil
	}
	return 0, domain.ErrUnauthenticated
}

type tokenParserFunc func(token string) (int64, error)

func (f tokenParserFunc) Parse(token string) (int64, error) {
	return f(token)
}

func newTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// authenticatedContext populates ctx with userID through middleware.Auth for handler unit tests.
func authenticatedContext(t *testing.T, ctx context.Context, userID int64) context.Context {
	t.Helper()

	if ctx == nil {
		ctx = context.Background()
	}

	mw, err := middleware.Auth(tokenParserFunc(func(string) (int64, error) {
		return userID, nil
	}))
	require.NoError(t, err)

	probe := httptest.NewRequestWithContext(ctx, stdhttp.MethodGet, "/", nil)
	probe.Header.Set("Authorization", "Bearer test-token")

	var authedCtx context.Context
	rec := httptest.NewRecorder()
	mw(stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		authedCtx = r.Context()
		w.WriteHeader(stdhttp.StatusOK)
	})).ServeHTTP(rec, probe)

	require.Equal(t, stdhttp.StatusOK, rec.Code)
	require.NotNil(t, authedCtx)
	return authedCtx
}

func validTestRouterDeps() httpapi.RouterDeps {
	return httpapi.RouterDeps{
		Logger:         newTestLogger(),
		TokenParser:    &stubRouterTokenParser{},
		AuthService:    &stubAuthService{},
		OrderService:   &stubOrderService{},
		BalanceService: &stubBalanceService{},
		TokenTTL:       24 * time.Hour,
	}
}

func TestNewRouter_NilDependencies(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		mutate      func(*httpapi.RouterDeps)
		wantErrIs   error
		wantErrPart string
	}{
		{
			name: "nil logger",
			mutate: func(d *httpapi.RouterDeps) {
				d.Logger = nil
			},
			wantErrIs:   httpapi.ErrNilDependency,
			wantErrPart: "logger",
		},
		{
			name: "nil token parser",
			mutate: func(d *httpapi.RouterDeps) {
				d.TokenParser = nil
			},
			wantErrIs:   httpapi.ErrNilDependency,
			wantErrPart: "token parser",
		},
		{
			name: "nil auth service",
			mutate: func(d *httpapi.RouterDeps) {
				d.AuthService = nil
			},
			wantErrIs:   httpapi.ErrNilDependency,
			wantErrPart: "auth service",
		},
		{
			name: "nil order service",
			mutate: func(d *httpapi.RouterDeps) {
				d.OrderService = nil
			},
			wantErrIs:   httpapi.ErrNilDependency,
			wantErrPart: "order service",
		},
		{
			name: "nil balance service",
			mutate: func(d *httpapi.RouterDeps) {
				d.BalanceService = nil
			},
			wantErrIs:   httpapi.ErrNilDependency,
			wantErrPart: "balance service",
		},
		{
			name: "non-positive token TTL",
			mutate: func(d *httpapi.RouterDeps) {
				d.TokenTTL = 0
			},
			wantErrIs:   httpapi.ErrInvalidConfig,
			wantErrPart: "token TTL",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			deps := validTestRouterDeps()
			tc.mutate(&deps)

			router, err := httpapi.NewRouter(deps)
			require.ErrorIs(t, err, tc.wantErrIs)
			assert.ErrorContains(t, err, tc.wantErrPart)
			assert.Nil(t, router)
		})
	}
}

func TestNewRouter(t *testing.T) {
	t.Parallel()

	router, err := httpapi.NewRouter(httpapi.RouterDeps{
		Logger:      newTestLogger(),
		TokenParser: &stubRouterTokenParser{},
		TokenTTL:    time.Hour,
		AuthService: &stubAuthService{
			registerFn: func(ctx context.Context, login, password string) (string, error) {
				return "router-token", nil
			},
			loginFn: func(ctx context.Context, login, password string) (string, error) {
				return "router-token", nil
			},
		},
		OrderService: &stubOrderService{
			submitFn: func(ctx context.Context, userID int64, number string) error {
				assert.Equal(t, int64(11), userID)
				return nil
			},
			listFn: func(ctx context.Context, userID int64) ([]domain.Order, error) {
				return nil, nil
			},
		},
		BalanceService: &stubBalanceService{
			getBalanceFn: func(ctx context.Context, userID int64) (domain.Balance, error) {
				assert.Equal(t, int64(11), userID)
				return domain.Balance{Current: decimal.NewFromInt(100), Withdrawn: decimal.Zero}, nil
			},
			withdrawFn: func(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error {
				assert.Equal(t, int64(11), userID)
				return nil
			},
			listWithdrawalsFn: func(ctx context.Context, userID int64) ([]domain.Withdrawal, error) {
				return nil, nil
			},
		},
	})
	require.NoError(t, err)
	require.NotNil(t, router)

	t.Run("GET /health returns 200 JSON", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequest(stdhttp.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		res := rec.Result()
		defer func() {
			_ = res.Body.Close()
		}()

		assert.Equal(t, stdhttp.StatusOK, res.StatusCode)
		assert.Equal(t, "application/json", res.Header.Get("Content-Type"))

		body, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		assert.JSONEq(t, `{"status":"ok"}`, string(body))
	})

	t.Run("GET /health supports gzip compression", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequest(stdhttp.MethodGet, "/health", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		res := rec.Result()
		defer func() {
			_ = res.Body.Close()
		}()

		assert.Equal(t, stdhttp.StatusOK, res.StatusCode)
		assert.Equal(t, "gzip", res.Header.Get("Content-Encoding"))

		gz, err := gzip.NewReader(res.Body)
		require.NoError(t, err)
		defer func() {
			require.NoError(t, gz.Close())
		}()

		body, err := io.ReadAll(gz)
		require.NoError(t, err)
		assert.JSONEq(t, `{"status":"ok"}`, string(body))
	})

	t.Run("POST /api/user/register routes to AuthHandler", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequest(stdhttp.MethodPost, "/api/user/register", strings.NewReader(`{"login":"u","password":"p"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		res := rec.Result()
		defer func() {
			_ = res.Body.Close()
		}()

		assert.Equal(t, stdhttp.StatusOK, res.StatusCode)
		assert.Equal(t, "Bearer router-token", res.Header.Get("Authorization"))
		cookies := res.Cookies()
		require.Len(t, cookies, 1)
		assert.Equal(t, int(time.Hour.Seconds()), cookies[0].MaxAge)
	})

	t.Run("POST /api/user/login routes to AuthHandler", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequest(stdhttp.MethodPost, "/api/user/login", strings.NewReader(`{"login":"u","password":"p"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		res := rec.Result()
		defer func() {
			_ = res.Body.Close()
		}()

		assert.Equal(t, stdhttp.StatusOK, res.StatusCode)
		assert.Equal(t, "Bearer router-token", res.Header.Get("Authorization"))
		cookies := res.Cookies()
		require.Len(t, cookies, 1)
		assert.Equal(t, int(time.Hour.Seconds()), cookies[0].MaxAge)
	})

	t.Run("protected routes reject unauthenticated requests with 401", func(t *testing.T) {
		t.Parallel()

		reqs := []*stdhttp.Request{
			httptest.NewRequest(stdhttp.MethodPost, "/api/user/orders", strings.NewReader("12345678903")),
			httptest.NewRequest(stdhttp.MethodGet, "/api/user/orders", nil),
			httptest.NewRequest(stdhttp.MethodGet, "/api/user/balance", nil),
			httptest.NewRequest(stdhttp.MethodPost, "/api/user/balance/withdraw", strings.NewReader(`{"order":"2377225624","sum":10}`)),
			httptest.NewRequest(stdhttp.MethodGet, "/api/user/withdrawals", nil),
		}

		for _, req := range reqs {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			assert.Equal(t, stdhttp.StatusUnauthorized, rec.Code, "expected 401 for %s %s", req.Method, req.URL.Path)
		}
	})

	t.Run("protected order and balance routes accept valid Bearer token", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			method string
			path   string
			body   string
			want   int
		}{
			{stdhttp.MethodPost, "/api/user/orders", "12345678903", stdhttp.StatusAccepted},
			{stdhttp.MethodGet, "/api/user/orders", "", stdhttp.StatusNoContent},
			{stdhttp.MethodGet, "/api/user/balance", "", stdhttp.StatusOK},
			{stdhttp.MethodPost, "/api/user/balance/withdraw", `{"order":"2377225624","sum":10}`, stdhttp.StatusOK},
			{stdhttp.MethodGet, "/api/user/withdrawals", "", stdhttp.StatusNoContent},
		}

		for _, tc := range cases {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Authorization", "Bearer valid-token")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			assert.Equal(t, tc.want, rec.Code, "unexpected status for %s %s", tc.method, tc.path)
		}
	})

	t.Run("unknown route returns 404", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequest(stdhttp.MethodGet, "/nonexistent", nil)
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		assert.Equal(t, stdhttp.StatusNotFound, rec.Code)
	})
}
