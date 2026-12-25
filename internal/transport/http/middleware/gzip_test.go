package middleware_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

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

type minimalResponseWriter struct {
	header     http.Header
	statusCode int
	body       bytes.Buffer
}

func (m *minimalResponseWriter) Header() http.Header {
	if m.header == nil {
		m.header = make(http.Header)
	}
	return m.header
}

func (m *minimalResponseWriter) WriteHeader(statusCode int) {
	if m.statusCode == 0 {
		m.statusCode = statusCode
	}
}

func (m *minimalResponseWriter) Write(p []byte) (int, error) {
	if m.statusCode == 0 {
		m.statusCode = http.StatusOK
	}
	return m.body.Write(p)
}

type deadlineResponseWriter struct {
	*httptest.ResponseRecorder
	writeDeadline time.Time
	called        bool
}

func (d *deadlineResponseWriter) SetWriteDeadline(deadline time.Time) error {
	d.called = true
	d.writeDeadline = deadline
	return nil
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

	t.Run("does not compress response without Accept-Encoding gzip and sets Vary", func(t *testing.T) {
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
		assert.Contains(t, res.Header.Values("Vary"), "Accept-Encoding")

		rawBody, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		assert.Equal(t, payload, string(rawBody))
	})

	t.Run("does not compress when gzip has q=0 and sets Vary", func(t *testing.T) {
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
		assert.Contains(t, res.Header.Values("Vary"), "Accept-Encoding")
	})

	t.Run("does not compress HEAD request and sets Vary", func(t *testing.T) {
		t.Parallel()

		headHandler := middleware.Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequest(http.MethodHead, "/test", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()

		headHandler.ServeHTTP(rec, req)

		res := rec.Result()
		defer func() {
			_ = res.Body.Close()
		}()

		assert.Equal(t, http.StatusOK, res.StatusCode)
		assert.Empty(t, res.Header.Get("Content-Encoding"))
		assert.Contains(t, res.Header.Values("Vary"), "Accept-Encoding")
	})

	t.Run("does not recompress when Content-Encoding is set and avoids duplicate Vary", func(t *testing.T) {
		t.Parallel()

		preEncodedHandler := middleware.Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Encoding", "identity")
			w.Header().Add("Vary", "Accept-Encoding")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(payload))
		}))

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()

		preEncodedHandler.ServeHTTP(rec, req)

		res := rec.Result()
		defer func() {
			_ = res.Body.Close()
		}()

		assert.Equal(t, http.StatusOK, res.StatusCode)
		assert.Equal(t, "identity", res.Header.Get("Content-Encoding"))
		assert.Equal(t, []string{"Accept-Encoding"}, res.Header.Values("Vary"))

		rawBody, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		assert.Equal(t, payload, string(rawBody))
	})

	t.Run("preserves Vary Accept-Encoding when handler replaces Vary header", func(t *testing.T) {
		t.Parallel()

		varyHandler := middleware.Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Vary", "Origin")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(payload))
		}))

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()

		varyHandler.ServeHTTP(rec, req)

		res := rec.Result()
		defer func() {
			_ = res.Body.Close()
		}()

		assert.Equal(t, http.StatusOK, res.StatusCode)
		assert.Equal(t, "gzip", res.Header.Get("Content-Encoding"))
		assert.ElementsMatch(t, []string{"Origin", "Accept-Encoding"}, res.Header.Values("Vary"))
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
			assert.Contains(t, res.Header.Values("Vary"), "Accept-Encoding")

			body, err := io.ReadAll(res.Body)
			require.NoError(t, err)
			assert.Empty(t, body)
		})
	}
}

func TestGzip_StreamingAndResponseController(t *testing.T) {
	t.Parallel()

	t.Run("flushes compressed chunks via http.Flusher", func(t *testing.T) {
		t.Parallel()

		rec := httptest.NewRecorder()
		var flushedBeforeEnd bool
		var flushedMoreBytes bool

		handler := middleware.Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			flusher, ok := w.(http.Flusher)
			require.True(t, ok)

			_, err := w.Write([]byte("chunk-1;"))
			require.NoError(t, err)

			lenBeforeFlush := rec.Body.Len()
			flusher.Flush()
			flushedBeforeEnd = rec.Flushed
			flushedMoreBytes = rec.Body.Len() > lenBeforeFlush

			_, err = w.Write([]byte("chunk-2"))
			require.NoError(t, err)
			flusher.Flush()
		}))

		req := httptest.NewRequest(http.MethodGet, "/stream", nil)
		req.Header.Set("Accept-Encoding", "gzip")

		handler.ServeHTTP(rec, req)

		res := rec.Result()
		defer func() {
			_ = res.Body.Close()
		}()

		assert.True(t, flushedBeforeEnd)
		assert.True(t, flushedMoreBytes)
		assert.Equal(t, "gzip", res.Header.Get("Content-Encoding"))
		assert.Contains(t, res.Header.Values("Vary"), "Accept-Encoding")

		rawBody, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		assert.Equal(t, "chunk-1;chunk-2", string(decompressBytes(t, rawBody)))
	})

	t.Run("flushes compressed chunks via ResponseController through RequestLogger", func(t *testing.T) {
		t.Parallel()

		logMW, err := middleware.RequestLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
		require.NoError(t, err)

		rec := httptest.NewRecorder()
		var flushErr error
		var flushedMoreBytes bool

		handler := logMW(middleware.Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, writeErr := w.Write([]byte("part-1;"))
			require.NoError(t, writeErr)

			lenBeforeFlush := rec.Body.Len()
			flushErr = http.NewResponseController(w).Flush()
			flushedMoreBytes = rec.Body.Len() > lenBeforeFlush

			_, writeErr = w.Write([]byte("part-2"))
			require.NoError(t, writeErr)
		})))

		req := httptest.NewRequest(http.MethodGet, "/stream", nil)
		req.Header.Set("Accept-Encoding", "gzip")

		handler.ServeHTTP(rec, req)

		res := rec.Result()
		defer func() {
			_ = res.Body.Close()
		}()

		require.NoError(t, flushErr)
		assert.True(t, rec.Flushed)
		assert.True(t, flushedMoreBytes)
		assert.Equal(t, "gzip", res.Header.Get("Content-Encoding"))

		rawBody, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		assert.Equal(t, "part-1;part-2", string(decompressBytes(t, rawBody)))
	})

	t.Run("flush before first write commits headers without corrupting subsequent writes", func(t *testing.T) {
		t.Parallel()

		rec := httptest.NewRecorder()
		var flushErr error

		handler := middleware.Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusCreated)
			flushErr = http.NewResponseController(w).Flush()
			_, writeErr := w.Write([]byte("plain-stream"))
			require.NoError(t, writeErr)
		}))

		req := httptest.NewRequest(http.MethodGet, "/stream", nil)
		req.Header.Set("Accept-Encoding", "gzip")

		handler.ServeHTTP(rec, req)

		res := rec.Result()
		defer func() {
			_ = res.Body.Close()
		}()

		require.NoError(t, flushErr)
		assert.True(t, rec.Flushed)
		assert.Equal(t, http.StatusCreated, res.StatusCode)
		assert.Empty(t, res.Header.Get("Content-Encoding"))
		assert.Contains(t, res.Header.Values("Vary"), "Accept-Encoding")

		rawBody, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		assert.Equal(t, "plain-stream", string(rawBody))
	})

	t.Run("ResponseController Flush returns ErrNotSupported when underlying writer cannot flush", func(t *testing.T) {
		t.Parallel()

		mw := &minimalResponseWriter{}
		var flushErr error

		handler := middleware.Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, writeErr := w.Write([]byte("data"))
			require.NoError(t, writeErr)
			flushErr = http.NewResponseController(w).Flush()
		}))

		req := httptest.NewRequest(http.MethodGet, "/stream", nil)
		req.Header.Set("Accept-Encoding", "gzip")

		handler.ServeHTTP(mw, req)

		require.ErrorIs(t, flushErr, http.ErrNotSupported)
	})

	t.Run("exposes underlying ResponseWriter via Unwrap for ResponseController operations", func(t *testing.T) {
		t.Parallel()

		dw := &deadlineResponseWriter{ResponseRecorder: httptest.NewRecorder()}
		deadline := time.Now().Add(time.Second)
		var deadlineErr error

		handler := middleware.Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			deadlineErr = http.NewResponseController(w).SetWriteDeadline(deadline)
			w.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequest(http.MethodGet, "/stream", nil)
		req.Header.Set("Accept-Encoding", "gzip")

		handler.ServeHTTP(dw, req)

		require.NoError(t, deadlineErr)
		assert.True(t, dw.called)
		assert.Equal(t, deadline, dw.writeDeadline)
	})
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
