package middleware_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/astre-ash/gophermart/internal/transport/http/middleware"
)

func TestRequestLogger(t *testing.T) {
	t.Parallel()

	t.Run("logs method, path, status, bytes, and duration", func(t *testing.T) {
		t.Parallel()

		var buf bytes.Buffer
		log := slog.New(slog.NewJSONHandler(&buf, nil))

		mw, err := middleware.RequestLogger(log)
		require.NoError(t, err)
		require.NotNil(t, mw)

		handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte("created"))
		}))

		req := httptest.NewRequest(http.MethodPost, "/api/user/orders", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusCreated, rec.Code)

		var entry map[string]any
		require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
		assert.Equal(t, "http request", entry["msg"])
		assert.Equal(t, http.MethodPost, entry["method"])
		assert.Equal(t, "/api/user/orders", entry["path"])
		assert.Equal(t, float64(http.StatusCreated), entry["status"])
		assert.Equal(t, float64(len("created")), entry["bytes"])
		assert.Contains(t, entry, "duration")
	})

	t.Run("defaults status to 200 when handler writes nothing", func(t *testing.T) {
		t.Parallel()

		var buf bytes.Buffer
		log := slog.New(slog.NewJSONHandler(&buf, nil))

		mw, err := middleware.RequestLogger(log)
		require.NoError(t, err)

		handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		var entry map[string]any
		require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
		assert.Equal(t, float64(http.StatusOK), entry["status"])
		assert.Equal(t, float64(0), entry["bytes"])
	})

	t.Run("sets status 200 on implicit Write and ignores subsequent WriteHeader", func(t *testing.T) {
		t.Parallel()

		var buf bytes.Buffer
		log := slog.New(slog.NewJSONHandler(&buf, nil))

		mw, err := middleware.RequestLogger(log)
		require.NoError(t, err)

		handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("ok"))
			w.WriteHeader(http.StatusInternalServerError)
		}))

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)

		var entry map[string]any
		require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
		assert.Equal(t, float64(http.StatusOK), entry["status"])
		assert.Equal(t, float64(len("ok")), entry["bytes"])
	})

	t.Run("ignores duplicate WriteHeader calls and logs first status", func(t *testing.T) {
		t.Parallel()

		var buf bytes.Buffer
		log := slog.New(slog.NewJSONHandler(&buf, nil))

		mw, err := middleware.RequestLogger(log)
		require.NoError(t, err)

		handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusCreated)
			w.WriteHeader(http.StatusInternalServerError)
		}))

		req := httptest.NewRequest(http.MethodPost, "/api/user/orders", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusCreated, rec.Code)

		var entry map[string]any
		require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
		assert.Equal(t, float64(http.StatusCreated), entry["status"])
	})

	t.Run("exposes underlying ResponseWriter via Unwrap for ResponseController", func(t *testing.T) {
		t.Parallel()

		var buf bytes.Buffer
		log := slog.New(slog.NewJSONHandler(&buf, nil))

		mw, err := middleware.RequestLogger(log)
		require.NoError(t, err)

		var flushErr error
		handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			flushErr = http.NewResponseController(w).Flush()
		}))

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		require.NoError(t, flushErr)
		assert.True(t, rec.Flushed)
	})

	t.Run("returns ErrNilDependency when logger is nil", func(t *testing.T) {
		t.Parallel()

		mw, err := middleware.RequestLogger(nil)
		require.ErrorIs(t, err, middleware.ErrNilDependency)
		assert.ErrorContains(t, err, "logger")
		assert.Nil(t, mw)
	})
}

func TestTimeout(t *testing.T) {
	t.Parallel()

	t.Run("sets context deadline when duration is positive", func(t *testing.T) {
		t.Parallel()

		var hasDeadline bool
		handler := middleware.Timeout(2 * time.Second)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, hasDeadline = r.Context().Deadline()
			w.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assert.True(t, hasDeadline)
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("leaves context unchanged when duration is non-positive", func(t *testing.T) {
		t.Parallel()

		var hasDeadline bool
		handler := middleware.Timeout(0)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, hasDeadline = r.Context().Deadline()
			w.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assert.False(t, hasDeadline)
		assert.Equal(t, http.StatusOK, rec.Code)
	})
}
