package http_test

import (
	"compress/gzip"
	"context"
	"io"
	stdhttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	httpapi "github.com/astre-ash/gophermart/internal/transport/http"
)

func TestNewRouter(t *testing.T) {
	t.Parallel()

	router := httpapi.NewRouter(httpapi.RouterDeps{
		AuthService: &stubAuthService{
			registerFn: func(ctx context.Context, login, password string) (string, error) {
				return "router-token", nil
			},
			loginFn: func(ctx context.Context, login, password string) (string, error) {
				return "router-token", nil
			},
		},
	})

	t.Run("GET /health returns 200 JSON", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequest(stdhttp.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		res := rec.Result()
		defer res.Body.Close()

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
		defer res.Body.Close()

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

		assert.Equal(t, stdhttp.StatusOK, rec.Code)
		assert.Equal(t, "Bearer router-token", rec.Header().Get("Authorization"))
	})

	t.Run("POST /api/user/login routes to AuthHandler", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequest(stdhttp.MethodPost, "/api/user/login", strings.NewReader(`{"login":"u","password":"p"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		assert.Equal(t, stdhttp.StatusOK, rec.Code)
		assert.Equal(t, "Bearer router-token", rec.Header().Get("Authorization"))
	})

	t.Run("unknown route returns 404", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequest(stdhttp.MethodGet, "/nonexistent", nil)
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		assert.Equal(t, stdhttp.StatusNotFound, rec.Code)
	})
}
