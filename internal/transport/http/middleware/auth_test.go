package middleware_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/astre-ash/gophermart/internal/transport/http/middleware"
)

type stubTokenParser struct {
	parseFn func(token string) (int64, error)
}

func (s *stubTokenParser) Parse(token string) (int64, error) {
	return s.parseFn(token)
}

func TestAuthMiddleware(t *testing.T) {
	t.Parallel()

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uid, ok := middleware.UserIDFromContext(r.Context())
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		assert.Equal(t, int64(42), uid)
		w.WriteHeader(http.StatusOK)
	})

	t.Run("accepts Bearer Authorization header", func(t *testing.T) {
		t.Parallel()

		parser := &stubTokenParser{
			parseFn: func(token string) (int64, error) {
				assert.Equal(t, "valid-jwt", token)
				return 42, nil
			},
		}

		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer valid-jwt")
		rec := httptest.NewRecorder()

		middleware.Auth(parser)(okHandler).ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("accepts raw Authorization header without Bearer prefix", func(t *testing.T) {
		t.Parallel()

		parser := &stubTokenParser{
			parseFn: func(token string) (int64, error) {
				assert.Equal(t, "raw-jwt", token)
				return 42, nil
			},
		}

		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "raw-jwt")
		rec := httptest.NewRecorder()

		middleware.Auth(parser)(okHandler).ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("accepts auth cookie when Authorization header is absent", func(t *testing.T) {
		t.Parallel()

		parser := &stubTokenParser{
			parseFn: func(token string) (int64, error) {
				assert.Equal(t, "cookie-jwt", token)
				return 42, nil
			},
		}

		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.AddCookie(&http.Cookie{Name: middleware.AuthCookieName, Value: "cookie-jwt"})
		rec := httptest.NewRecorder()

		middleware.Auth(parser)(okHandler).ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("returns 401 when credentials are missing", func(t *testing.T) {
		t.Parallel()

		parser := &stubTokenParser{
			parseFn: func(token string) (int64, error) {
				t.Fatal("parser should not be called when token is missing")
				return 0, nil
			},
		}

		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		rec := httptest.NewRecorder()

		middleware.Auth(parser)(okHandler).ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})

	t.Run("returns 401 when token parsing fails", func(t *testing.T) {
		t.Parallel()

		parser := &stubTokenParser{
			parseFn: func(token string) (int64, error) {
				return 0, errors.New("invalid token")
			},
		}

		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer bad-token")
		rec := httptest.NewRecorder()

		middleware.Auth(parser)(okHandler).ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})

	t.Run("returns 500 when parser dependency is nil", func(t *testing.T) {
		t.Parallel()

		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		rec := httptest.NewRecorder()

		middleware.Auth(nil)(okHandler).ServeHTTP(rec, req)
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
	})
}
