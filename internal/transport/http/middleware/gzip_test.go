package middleware_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/astre-ash/gophermart/internal/transport/http/middleware"
)

func compressBytes(t *testing.T, data []byte) []byte {
	t.Helper()

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	_, err := gz.Write(data)
	require.NoError(t, err)
	require.NoError(t, gz.Close())
	return buf.Bytes()
}

func decompressBytes(t *testing.T, data []byte) []byte {
	t.Helper()

	gz, err := gzip.NewReader(bytes.NewReader(data))
	require.NoError(t, err)
	defer func() {
		require.NoError(t, gz.Close())
	}()

	out, err := io.ReadAll(gz)
	require.NoError(t, err)
	return out
}

func TestGzip_ResponseCompression(t *testing.T) {
	t.Parallel()

	payload := `{"status":"ok","items":[1,2,3]}`
	handler := middleware.Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(payload))
	}))

	t.Run("compresses response when Accept-Encoding includes gzip", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("Accept-Encoding", "deflate, gzip")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		res := rec.Result()

		defer func() {
			_ = res.Body.Close()
		}()

		assert.Equal(t, http.StatusOK, res.StatusCode)
		assert.Equal(t, "gzip", res.Header.Get("Content-Encoding"))
		assert.Contains(t, res.Header.Values("Vary"), "Accept-Encoding")

		rawBody, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		assert.Equal(t, payload, string(decompressBytes(t, rawBody)))
	})

	t.Run("does not compress response without Accept-Encoding gzip", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		res := rec.Result()

		defer func() {
			_ = res.Body.Close()
		}()

		assert.Equal(t, http.StatusOK, res.StatusCode)
		assert.Empty(t, res.Header.Get("Content-Encoding"))

		rawBody, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		assert.Equal(t, payload, string(rawBody))
	})

	t.Run("does not compress when gzip has q=0", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("Accept-Encoding", "gzip;q=0")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		res := rec.Result()

		defer func() {
			_ = res.Body.Close()
		}()

		assert.Equal(t, http.StatusOK, res.StatusCode)
		assert.Empty(t, res.Header.Get("Content-Encoding"))
	})
}

func TestGzip_EmptyAndNoContentResponses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
	}{
		{name: "204 No Content omits gzip header and body", statusCode: http.StatusNoContent},
		{name: "200 OK without body omits gzip header", statusCode: http.StatusOK},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			handler := middleware.Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.statusCode)
			}))

			req := httptest.NewRequest(http.MethodGet, "/empty", nil)
			req.Header.Set("Accept-Encoding", "gzip")
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			res := rec.Result()
			defer func() {
				_ = res.Body.Close()
			}()

			assert.Equal(t, tc.statusCode, res.StatusCode)
			assert.Empty(t, res.Header.Get("Content-Encoding"))

			body, err := io.ReadAll(res.Body)
			require.NoError(t, err)
			assert.Empty(t, body)
		})
	}
}

func TestGzip_RequestDecompression(t *testing.T) {
	t.Parallel()

	handler := middleware.Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}))

	t.Run("decompresses gzip request body", func(t *testing.T) {
		t.Parallel()

		original := []byte("12345678903")
		req := httptest.NewRequest(http.MethodPost, "/api/user/orders", bytes.NewReader(compressBytes(t, original)))
		req.Header.Set("Content-Encoding", "gzip")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		res := rec.Result()
		defer func() {
			_ = res.Body.Close()
		}()

		assert.Equal(t, http.StatusOK, res.StatusCode)
		body, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		assert.Equal(t, original, body)
	})

	t.Run("returns 400 on invalid gzip request body", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequest(http.MethodPost, "/api/user/orders", bytes.NewBufferString("not-gzip-data"))
		req.Header.Set("Content-Encoding", "gzip")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		res := rec.Result()
		defer func() {
			_ = res.Body.Close()
		}()

		assert.Equal(t, http.StatusBadRequest, res.StatusCode)
	})
}
