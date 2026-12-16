// Package service implements core application business logic and coordinates
// repositories, external clients, and security primitives.
package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/astre-ash/gophermart/internal/domain"
)

// ErrNilDependency is returned when a required service dependency is nil.
var ErrNilDependency = errors.New("service dependency cannot be nil")

// UserRepository defines the persistence operations required by AuthService.
type UserRepository interface {
	CreateUser(ctx context.Context, login, passwordHash string) (domain.User, error)
	GetByLogin(ctx context.Context, login string) (domain.User, error)
}

// PasswordHasher hashes plaintext passwords and compares them with stored hashes.
type PasswordHasher interface {
	Hash(password string) (string, error)
	Compare(hash, password string) error
}

// TokenIssuer generates signed authentication tokens for authenticated users.
type TokenIssuer interface {
	Generate(userID int64) (string, error)
}

// AuthService handles user registration and credential-based authentication.
type AuthService struct {
	users  UserRepository
	hasher PasswordHasher
	tokens TokenIssuer
}

// NewAuthService constructs an AuthService with explicit dependencies.
func NewAuthService(users UserRepository, hasher PasswordHasher, tokens TokenIssuer) (*AuthService, error) {
	if users == nil || hasher == nil || tokens == nil {
		return nil, ErrNilDependency
	}
	return &AuthService{
		users:  users,
		hasher: hasher,
		tokens: tokens,
	}, nil
}

// Register creates a new user account and immediately returns an authentication token.
func (s *AuthService) Register(ctx context.Context, login, password string) (string, error) {
	if err := validateCredentialsInput(login, password); err != nil {
		return "", err
	}

	hash, err := s.hasher.Hash(password)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}

	user, err := s.users.CreateUser(ctx, login, hash)
	if err != nil {
		return "", fmt.Errorf("create user: %w", err)
	}

	token, err := s.tokens.Generate(user.ID)
	if err != nil {
		return "", fmt.Errorf("issue auth token: %w", err)
	}

	return token, nil
}

// Login verifies user credentials and returns a signed authentication token.
func (s *AuthService) Login(ctx context.Context, login, password string) (string, error) {
	if err := validateCredentialsInput(login, password); err != nil {
		return "", err
	}

	user, err := s.users.GetByLogin(ctx, login)
	if err != nil {
		if errors.Is(err, domain.ErrUserNotFound) {
			return "", domain.ErrInvalidCredentials
		}
		return "", fmt.Errorf("get user by login: %w", err)
	}

	if err := s.hasher.Compare(user.PasswordHash, password); err != nil {
		return "", fmt.Errorf("verify credentials: %w", err)
	}

	token, err := s.tokens.Generate(user.ID)
	if err != nil {
		return "", fmt.Errorf("issue auth token: %w", err)
	}

	return token, nil
}

func validateCredentialsInput(login, password string) error {
	if strings.TrimSpace(login) == "" || password == "" {
		return fmt.Errorf("%w: login and password are required", domain.ErrInvalidInput)
	}
	return nil
}
