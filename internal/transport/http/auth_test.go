package http_test

import (
	"context"
	"errors"
	stdhttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/astre-ash/gophermart/internal/domain"
	httpapi "github.com/astre-ash/gophermart/internal/transport/http"
	"github.com/astre-ash/gophermart/internal/transport/http/middleware"
)

type stubAuthService struct {
	registerFn func(ctx context.Context, login, password string) (string, error)
	loginFn    func(ctx context.Context, login, password string) (string, error)
}

func (s *stubAuthService) Register(ctx context.Context, login, password string) (string, error) {
	return s.registerFn(ctx, login, password)
}

func (s *stubAuthService) Login(ctx context.Context, login, password string) (string, error) {
	return s.loginFn(ctx, login, password)
}

func defaultAuthCookieConfig() httpapi.AuthCookieConfig {
	return httpapi.AuthCookieConfig{
		TokenTTL: 24 * time.Hour,
		Secure:   false,
	}
}

func TestNewAuthHandler(t *testing.T) {
	t.Parallel()

	t.Run("returns ErrNilDependency when auth service is nil", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewAuthHandler(nil, newTestLogger(), defaultAuthCookieConfig())
		require.ErrorIs(t, err, httpapi.ErrNilDependency)
		assert.ErrorContains(t, err, "auth service")
		assert.Nil(t, h)
	})

	t.Run("returns ErrNilDependency when logger is nil", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewAuthHandler(&stubAuthService{}, nil, defaultAuthCookieConfig())
		require.ErrorIs(t, err, httpapi.ErrNilDependency)
		assert.ErrorContains(t, err, "logger")
		assert.Nil(t, h)
	})

	t.Run("returns ErrInvalidConfig when token TTL is non-positive", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewAuthHandler(&stubAuthService{}, newTestLogger(), httpapi.AuthCookieConfig{TokenTTL: 0})
		require.ErrorIs(t, err, httpapi.ErrInvalidConfig)
		assert.Nil(t, h)
	})

	t.Run("succeeds with valid dependencies and cookie config", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewAuthHandler(&stubAuthService{}, newTestLogger(), defaultAuthCookieConfig())
		require.NoError(t, err)
		assert.NotNil(t, h)
	})
}

func TestAuthHandler_Register(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		body       string
		service    *stubAuthService
		cookieCfg  httpapi.AuthCookieConfig
		wantStatus int
		wantToken  string
	}{
		{
			name: "successful registration sets Authorization header and persistent cookie",
			body: `{"login":"alice","password":"secret"}`,
			service: &stubAuthService{
				registerFn: func(ctx context.Context, login, password string) (string, error) {
					assert.Equal(t, "alice", login)
					assert.Equal(t, "secret", password)
					return "jwt-123", nil
				},
			},
			cookieCfg:  defaultAuthCookieConfig(),
			wantStatus: stdhttp.StatusOK,
			wantToken:  "jwt-123",
		},
		{
			name: "successful registration sets Secure cookie and custom TTL",
			body: `{"login":"alice","password":"secret"}`,
			service: &stubAuthService{
				registerFn: func(ctx context.Context, login, password string) (string, error) {
					return "jwt-secure", nil
				},
			},
			cookieCfg: httpapi.AuthCookieConfig{
				TokenTTL: 2 * time.Hour,
				Secure:   true,
			},
			wantStatus: stdhttp.StatusOK,
			wantToken:  "jwt-secure",
		},
		{
			name:       "malformed JSON returns 400",
			body:       `{"login":"alice"`,
			service:    &stubAuthService{},
			cookieCfg:  defaultAuthCookieConfig(),
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name:       "trailing JSON data returns 400",
			body:       `{"login":"alice","password":"secret"}{}`,
			service:    &stubAuthService{},
			cookieCfg:  defaultAuthCookieConfig(),
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name:       "body exceeding max size returns 400",
			body:       `{"login":"` + strings.Repeat("a", 1<<20) + `","password":"secret"}`,
			service:    &stubAuthService{},
			cookieCfg:  defaultAuthCookieConfig(),
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name: "ErrInvalidInput returns 400",
			body: `{"login":"","password":"secret"}`,
			service: &stubAuthService{
				registerFn: func(ctx context.Context, login, password string) (string, error) {
					return "", domain.ErrInvalidInput
				},
			},
			cookieCfg:  defaultAuthCookieConfig(),
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name: "ErrUserAlreadyExists returns 409",
			body: `{"login":"alice","password":"secret"}`,
			service: &stubAuthService{
				registerFn: func(ctx context.Context, login, password string) (string, error) {
					return "", domain.ErrUserAlreadyExists
				},
			},
			cookieCfg:  defaultAuthCookieConfig(),
			wantStatus: stdhttp.StatusConflict,
		},
		{
			name: "unexpected error returns 500",
			body: `{"login":"alice","password":"secret"}`,
			service: &stubAuthService{
				registerFn: func(ctx context.Context, login, password string) (string, error) {
					return "", errors.New("db failure")
				},
			},
			cookieCfg:  defaultAuthCookieConfig(),
			wantStatus: stdhttp.StatusInternalServerError,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h, err := httpapi.NewAuthHandler(tc.service, newTestLogger(), tc.cookieCfg)
			require.NoError(t, err)

			req := httptest.NewRequest(stdhttp.MethodPost, "/api/user/register", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()

			h.Register(rec, req)

			res := rec.Result()
			defer func() {
				_ = res.Body.Close()
			}()

			assert.Equal(t, tc.wantStatus, res.StatusCode)
			if tc.wantToken != "" {
				assert.Equal(t, "Bearer "+tc.wantToken, res.Header.Get("Authorization"))
				cookies := res.Cookies()
				require.Len(t, cookies, 1)
				assert.Equal(t, middleware.AuthCookieName, cookies[0].Name)
				assert.Equal(t, tc.wantToken, cookies[0].Value)
				assert.Equal(t, "/", cookies[0].Path)
				assert.Equal(t, int(tc.cookieCfg.TokenTTL.Seconds()), cookies[0].MaxAge)
				assert.WithinDuration(t, time.Now().UTC().Add(tc.cookieCfg.TokenTTL), cookies[0].Expires, 5*time.Second)
				assert.Equal(t, tc.cookieCfg.Secure, cookies[0].Secure)
				assert.True(t, cookies[0].HttpOnly)
				assert.Equal(t, stdhttp.SameSiteLaxMode, cookies[0].SameSite)
			}
		})
	}
}

func TestAuthHandler_Login(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		body       string
		service    *stubAuthService
		cookieCfg  httpapi.AuthCookieConfig
		wantStatus int
		wantToken  string
	}{
		{
			name: "successful login returns 200 with credentials",
			body: `{"login":"alice","password":"secret"}`,
			service: &stubAuthService{
				loginFn: func(ctx context.Context, login, password string) (string, error) {
					assert.Equal(t, "alice", login)
					assert.Equal(t, "secret", password)
					return "jwt-login", nil
				},
			},
			cookieCfg:  defaultAuthCookieConfig(),
			wantStatus: stdhttp.StatusOK,
			wantToken:  "jwt-login",
		},
		{
			name: "successful login sets Secure cookie and matches TokenTTL",
			body: `{"login":"alice","password":"secret"}`,
			service: &stubAuthService{
				loginFn: func(ctx context.Context, login, password string) (string, error) {
					return "jwt-login-secure", nil
				},
			},
			cookieCfg: httpapi.AuthCookieConfig{
				TokenTTL: time.Hour,
				Secure:   true,
			},
			wantStatus: stdhttp.StatusOK,
			wantToken:  "jwt-login-secure",
		},
		{
			name:       "invalid JSON returns 400",
			body:       `not-json`,
			service:    &stubAuthService{},
			cookieCfg:  defaultAuthCookieConfig(),
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name:       "trailing JSON data returns 400",
			body:       `{"login":"alice","password":"secret"}{}`,
			service:    &stubAuthService{},
			cookieCfg:  defaultAuthCookieConfig(),
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name:       "body exceeding max size returns 400",
			body:       `{"login":"` + strings.Repeat("a", 1<<20) + `","password":"secret"}`,
			service:    &stubAuthService{},
			cookieCfg:  defaultAuthCookieConfig(),
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name: "ErrInvalidInput returns 400",
			body: `{"login":"alice","password":""}`,
			service: &stubAuthService{
				loginFn: func(ctx context.Context, login, password string) (string, error) {
					return "", domain.ErrInvalidInput
				},
			},
			cookieCfg:  defaultAuthCookieConfig(),
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name: "ErrInvalidCredentials returns 401",
			body: `{"login":"alice","password":"wrong"}`,
			service: &stubAuthService{
				loginFn: func(ctx context.Context, login, password string) (string, error) {
					return "", domain.ErrInvalidCredentials
				},
			},
			cookieCfg:  defaultAuthCookieConfig(),
			wantStatus: stdhttp.StatusUnauthorized,
		},
		{
			name: "unexpected error returns 500",
			body: `{"login":"alice","password":"secret"}`,
			service: &stubAuthService{
				loginFn: func(ctx context.Context, login, password string) (string, error) {
					return "", errors.New("timeout")
				},
			},
			cookieCfg:  defaultAuthCookieConfig(),
			wantStatus: stdhttp.StatusInternalServerError,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h, err := httpapi.NewAuthHandler(tc.service, newTestLogger(), tc.cookieCfg)
			require.NoError(t, err)

			req := httptest.NewRequest(stdhttp.MethodPost, "/api/user/login", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()

			h.Login(rec, req)

			res := rec.Result()
			defer func() {
				_ = res.Body.Close()
			}()

			assert.Equal(t, tc.wantStatus, res.StatusCode)
			if tc.wantToken != "" {
				assert.Equal(t, "Bearer "+tc.wantToken, res.Header.Get("Authorization"))
				cookies := res.Cookies()
				require.Len(t, cookies, 1)
				assert.Equal(t, middleware.AuthCookieName, cookies[0].Name)
				assert.Equal(t, tc.wantToken, cookies[0].Value)
				assert.Equal(t, "/", cookies[0].Path)
				assert.Equal(t, int(tc.cookieCfg.TokenTTL.Seconds()), cookies[0].MaxAge)
				assert.WithinDuration(t, time.Now().UTC().Add(tc.cookieCfg.TokenTTL), cookies[0].Expires, 5*time.Second)
				assert.Equal(t, tc.cookieCfg.Secure, cookies[0].Secure)
				assert.True(t, cookies[0].HttpOnly)
				assert.Equal(t, stdhttp.SameSiteLaxMode, cookies[0].SameSite)
			}
		})
	}

	t.Run("sub-second positive TokenTTL still produces positive MaxAge", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewAuthHandler(
			&stubAuthService{
				loginFn: func(ctx context.Context, login, password string) (string, error) {
					return "short-lived", nil
				},
			},
			newTestLogger(),
			httpapi.AuthCookieConfig{TokenTTL: 500 * time.Millisecond},
		)
		require.NoError(t, err)

		req := httptest.NewRequest(stdhttp.MethodPost, "/api/user/login", strings.NewReader(`{"login":"alice","password":"secret"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		h.Login(rec, req)

		res := rec.Result()
		defer func() {
			_ = res.Body.Close()
		}()

		cookies := res.Cookies()
		require.Len(t, cookies, 1)
		assert.Equal(t, 1, cookies[0].MaxAge)
	})
}
