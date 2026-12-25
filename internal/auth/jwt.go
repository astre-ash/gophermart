package auth

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/astre-ash/gophermart/internal/domain"
)

var (
	// ErrEmptySecret is returned when constructing a JWTManager with an empty signing key.
	ErrEmptySecret = errors.New("jwt secret cannot be empty")

	// ErrInvalidTokenTTL is returned when the token lifetime is non-positive.
	ErrInvalidTokenTTL = errors.New("jwt token TTL must be positive")
)

type tokenClaims struct {
	UserID int64 `json:"uid"`
	jwt.RegisteredClaims
}

// JWTManager issues and validates HMAC-SHA256 signed JWT access tokens.
type JWTManager struct {
	secret []byte
	ttl    time.Duration
}

// NewJWTManager constructs a JWTManager with the specified HMAC signing secret and token lifetime.
func NewJWTManager(secret string, ttl time.Duration) (*JWTManager, error) {
	if secret == "" {
		return nil, ErrEmptySecret
	}

	if ttl <= 0 {
		return nil, ErrInvalidTokenTTL
	}

	return &JWTManager{
		secret: []byte(secret),
		ttl:    ttl,
	}, nil
}

// Generate creates a signed JWT access token embedding userID.
func (m *JWTManager) Generate(userID int64) (string, error) {
	if userID <= 0 {
		return "", fmt.Errorf("%w: user id must be positive", domain.ErrInvalidInput)
	}

	now := time.Now().UTC()
	claims := tokenClaims{
		UserID: userID,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(m.ttl)),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(m.secret)

	if err != nil {
		return "", fmt.Errorf("sign jwt token: %w", err)
	}

	return signed, nil
}

// Parse verifies the JWT signature, algorithm, and expiration, returning the embedded user ID.
// Any missing, invalid, or expired token returns domain.ErrUnauthenticated.
func (m *JWTManager) Parse(tokenString string) (int64, error) {
	if tokenString == "" {
		return 0, domain.ErrUnauthenticated
	}

	var claims tokenClaims
	token, err := jwt.ParseWithClaims(
		tokenString,
		&claims,
		func(t *jwt.Token) (any, error) {
			return m.secret, nil
		},

		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
	)

	if err != nil || !token.Valid || claims.ExpiresAt == nil || claims.UserID <= 0 {
		return 0, domain.ErrUnauthenticated
	}

	return claims.UserID, nil
}
