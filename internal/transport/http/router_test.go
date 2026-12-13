package http_test

import (
	"compress/gzip"
	"io"
	stdhttp "net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	httpapi "github.com/astre-ash/gophermart/internal/transport/http"
)

func TestNewRouter(t *testing.T) {
	t.Parallel()

	router := httpapi.NewRouter(nil)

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

	t.Run("unknown route returns 404", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequest(stdhttp.MethodGet, "/nonexistent", nil)
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		assert.Equal(t, stdhttp.StatusNotFound, rec.Code)
	})
}
