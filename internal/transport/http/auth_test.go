package http_test

import (
	"context"
	"errors"
	stdhttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

func TestNewAuthHandler(t *testing.T) {
	t.Parallel()

	t.Run("returns ErrNilDependency when logger is nil", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewAuthHandler(&stubAuthService{}, nil)
		require.ErrorIs(t, err, httpapi.ErrNilDependency)
		assert.ErrorContains(t, err, "logger")
		assert.Nil(t, h)
	})

	t.Run("succeeds with non-nil logger", func(t *testing.T) {
		t.Parallel()

		h, err := httpapi.NewAuthHandler(&stubAuthService{}, newTestLogger())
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
		wantStatus int
		wantToken  string
	}{
		{
			name: "successful registration sets Authorization header and cookie",
			body: `{"login":"alice","password":"secret"}`,
			service: &stubAuthService{
				registerFn: func(ctx context.Context, login, password string) (string, error) {
					assert.Equal(t, "alice", login)
					assert.Equal(t, "secret", password)
					return "jwt-123", nil
				},
			},
			wantStatus: stdhttp.StatusOK,
			wantToken:  "jwt-123",
		},
		{
			name:       "malformed JSON returns 400",
			body:       `{"login":"alice"`,
			service:    &stubAuthService{},
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name:       "trailing JSON data returns 400",
			body:       `{"login":"alice","password":"secret"}{}`,
			service:    &stubAuthService{},
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name:       "body exceeding max size returns 400",
			body:       `{"login":"` + strings.Repeat("a", 1<<20) + `","password":"secret"}`,
			service:    &stubAuthService{},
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
			wantStatus: stdhttp.StatusInternalServerError,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h, err := httpapi.NewAuthHandler(tc.service, newTestLogger())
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
			wantStatus: stdhttp.StatusOK,
			wantToken:  "jwt-login",
		},
		{
			name:       "invalid JSON returns 400",
			body:       `not-json`,
			service:    &stubAuthService{},
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name:       "trailing JSON data returns 400",
			body:       `{"login":"alice","password":"secret"}{}`,
			service:    &stubAuthService{},
			wantStatus: stdhttp.StatusBadRequest,
		},
		{
			name:       "body exceeding max size returns 400",
			body:       `{"login":"` + strings.Repeat("a", 1<<20) + `","password":"secret"}`,
			service:    &stubAuthService{},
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
			wantStatus: stdhttp.StatusInternalServerError,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h, err := httpapi.NewAuthHandler(tc.service, newTestLogger())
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
				assert.True(t, cookies[0].HttpOnly)
				assert.Equal(t, stdhttp.SameSiteLaxMode, cookies[0].SameSite)
			}
		})
	}
}
