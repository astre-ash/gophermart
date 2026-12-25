package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	stdhttp "net/http"
	"time"

	"github.com/astre-ash/gophermart/internal/domain"
	"github.com/astre-ash/gophermart/internal/transport/http/middleware"
)

const maxAuthBodyBytes = 1 << 20 // 1 MiB

// ErrInvalidConfig is returned when HTTP handler or router configuration values are invalid.
var ErrInvalidConfig = errors.New("invalid http configuration")

// AuthService defines the user registration and authentication operations
// required by HTTP handlers.
type AuthService interface {
	Register(ctx context.Context, login, password string) (string, error)
	Login(ctx context.Context, login, password string) (string, error)
}

// AuthCookieConfig configures lifetime and security attributes for authentication cookies.
type AuthCookieConfig struct {
	// TokenTTL sets cookie MaxAge and Expires to match the JWT token lifetime. Must be positive.
	TokenTTL time.Duration

	// Secure sets the Secure attribute on auth cookies so browsers only transmit them over HTTPS.
	Secure bool
}

// AuthHandler handles HTTP endpoints for user registration and authentication.
type AuthHandler struct {
	service      AuthService
	log          *slog.Logger
	tokenTTL     time.Duration
	cookieSecure bool
}

// NewAuthHandler constructs an AuthHandler with the provided service, logger, and cookie settings.
func NewAuthHandler(service AuthService, log *slog.Logger, cookieCfg AuthCookieConfig) (*AuthHandler, error) {
	if service == nil {
		return nil, fmt.Errorf("%w: auth service", ErrNilDependency)
	}
	if log == nil {
		return nil, fmt.Errorf("%w: logger", ErrNilDependency)
	}
	if cookieCfg.TokenTTL <= 0 {
		return nil, fmt.Errorf("%w: token TTL must be positive", ErrInvalidConfig)
	}

	return &AuthHandler{
		service:      service,
		log:          log,
		tokenTTL:     cookieCfg.TokenTTL,
		cookieSecure: cookieCfg.Secure,
	}, nil
}

type authRequest struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

// Register handles POST /api/user/register.
// It creates a new user account and sets authentication credentials in the response.
func (h *AuthHandler) Register(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	req, ok := decodeAuthRequest(w, r)
	if !ok {
		return
	}

	token, err := h.service.Register(r.Context(), req.Login, req.Password)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidInput):
			w.WriteHeader(stdhttp.StatusBadRequest)

		case errors.Is(err, domain.ErrUserAlreadyExists):
			w.WriteHeader(stdhttp.StatusConflict)

		default:
			h.log.ErrorContext(r.Context(), "failed to register user", slog.Any("error", err))
			w.WriteHeader(stdhttp.StatusInternalServerError)
		}
		return
	}

	h.writeAuthSuccess(w, token)
}

// Login handles POST /api/user/login.
// It verifies user credentials and sets authentication credentials in the response.
func (h *AuthHandler) Login(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	req, ok := decodeAuthRequest(w, r)
	if !ok {
		return
	}

	token, err := h.service.Login(r.Context(), req.Login, req.Password)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidInput):
			w.WriteHeader(stdhttp.StatusBadRequest)

		case errors.Is(err, domain.ErrInvalidCredentials):
			w.WriteHeader(stdhttp.StatusUnauthorized)

		default:
			h.log.ErrorContext(r.Context(), "failed to login user", slog.Any("error", err))
			w.WriteHeader(stdhttp.StatusInternalServerError)
		}
		return
	}

	h.writeAuthSuccess(w, token)
}

func decodeAuthRequest(w stdhttp.ResponseWriter, r *stdhttp.Request) (authRequest, bool) {
	r.Body = stdhttp.MaxBytesReader(w, r.Body, maxAuthBodyBytes)
	defer func() {
		_ = r.Body.Close()
	}()

	var req authRequest
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		w.WriteHeader(stdhttp.StatusBadRequest)

		return authRequest{}, false
	}

	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		w.WriteHeader(stdhttp.StatusBadRequest)

		return authRequest{}, false
	}

	return req, true
}

func (h *AuthHandler) writeAuthSuccess(w stdhttp.ResponseWriter, token string) {
	w.Header().Set("Authorization", "Bearer "+token)

	maxAge := max(int(h.tokenTTL.Seconds()), 1)

	stdhttp.SetCookie(w, &stdhttp.Cookie{
		Name:     middleware.AuthCookieName,
		Value:    token,
		Path:     "/",
		Expires:  time.Now().UTC().Add(h.tokenTTL),
		MaxAge:   maxAge,
		Secure:   h.cookieSecure,
		HttpOnly: true,
		SameSite: stdhttp.SameSiteLaxMode,
	})

	w.WriteHeader(stdhttp.StatusOK)
}
