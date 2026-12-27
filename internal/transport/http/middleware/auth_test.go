package middleware_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/astre-ash/gophermart/internal/transport/http/middleware"
)

type stubTokenParser struct {
	parseFn func(token string) (int64, error)
}

func (s *stubTokenParser) Parse(token string) (int64, error) {
	return s.parseFn(token)
}

func TestUserIDFromContext(t *testing.T) {
	t.Parallel()

	t.Run("returns false when user ID is absent", func(t *testing.T) {
		t.Parallel()

		uid, ok := middleware.UserIDFromContext(context.Background())
		assert.False(t, ok)
		assert.Zero(t, uid)
	})

	t.Run("returns true when context is populated by Auth middleware", func(t *testing.T) {
		t.Parallel()

		mw, err := middleware.Auth(&stubTokenParser{
			parseFn: func(token string) (int64, error) {
				return 42, nil
			},
		})
		require.NoError(t, err)

		var (
			uid int64
			ok  bool
		)
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer valid-jwt")
		rec := httptest.NewRecorder()

		mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			uid, ok = middleware.UserIDFromContext(r.Context())
			w.WriteHeader(http.StatusOK)
		})).ServeHTTP(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.True(t, ok)
		assert.Equal(t, int64(42), uid)
	})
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

		mw, err := middleware.Auth(parser)
		require.NoError(t, err)
		require.NotNil(t, mw)

		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer valid-jwt")
		rec := httptest.NewRecorder()

		mw(okHandler).ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("accepts case-insensitive bearer prefix with extra spaces", func(t *testing.T) {
		t.Parallel()

		parser := &stubTokenParser{
			parseFn: func(token string) (int64, error) {
				assert.Equal(t, "valid-jwt", token)
				return 42, nil
			},
		}

		mw, err := middleware.Auth(parser)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "  bearer   valid-jwt  ")
		rec := httptest.NewRecorder()

		mw(okHandler).ServeHTTP(rec, req)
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

		mw, err := middleware.Auth(parser)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "raw-jwt")
		rec := httptest.NewRecorder()

		mw(okHandler).ServeHTTP(rec, req)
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

		mw, err := middleware.Auth(parser)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.AddCookie(&http.Cookie{Name: middleware.AuthCookieName, Value: "cookie-jwt"})
		rec := httptest.NewRecorder()

		mw(okHandler).ServeHTTP(rec, req)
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

		mw, err := middleware.Auth(parser)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		rec := httptest.NewRecorder()

		mw(okHandler).ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})

	t.Run("returns 401 when auth cookie is blank", func(t *testing.T) {
		t.Parallel()

		parser := &stubTokenParser{
			parseFn: func(token string) (int64, error) {
				t.Fatal("parser should not be called when cookie token is blank")
				return 0, nil
			},
		}

		mw, err := middleware.Auth(parser)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.AddCookie(&http.Cookie{Name: middleware.AuthCookieName, Value: "   "})
		rec := httptest.NewRecorder()

		mw(okHandler).ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})

	t.Run("returns 401 when token parsing fails", func(t *testing.T) {
		t.Parallel()

		parser := &stubTokenParser{
			parseFn: func(token string) (int64, error) {
				return 0, errors.New("invalid token")
			},
		}

		mw, err := middleware.Auth(parser)
		require.NoError(t, err)

		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer bad-token")
		rec := httptest.NewRecorder()

		mw(okHandler).ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})

	t.Run("returns 401 when parser returns non-positive user ID", func(t *testing.T) {
		t.Parallel()

		for _, invalidID := range []int64{0, -1} {
			parser := &stubTokenParser{
				parseFn: func(token string) (int64, error) {
					return invalidID, nil
				},
			}

			mw, err := middleware.Auth(parser)
			require.NoError(t, err)

			req := httptest.NewRequest(http.MethodGet, "/protected", nil)
			req.Header.Set("Authorization", "Bearer valid-jwt")
			rec := httptest.NewRecorder()

			mw(okHandler).ServeHTTP(rec, req)
			assert.Equal(t, http.StatusUnauthorized, rec.Code)
		}
	})

	t.Run("returns ErrNilDependency when parser dependency is nil", func(t *testing.T) {
		t.Parallel()

		mw, err := middleware.Auth(nil)
		require.ErrorIs(t, err, middleware.ErrNilDependency)
		assert.ErrorContains(t, err, "token parser")
		assert.Nil(t, mw)
	})
}
