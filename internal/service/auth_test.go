package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/astre-ash/gophermart/internal/auth"
	"github.com/astre-ash/gophermart/internal/domain"
	"github.com/astre-ash/gophermart/internal/service"
)

type stubUserRepo struct {
	createFn func(ctx context.Context, login, hash string) (domain.User, error)
	getFn    func(ctx context.Context, login string) (domain.User, error)
}

func (s *stubUserRepo) CreateUser(ctx context.Context, login, hash string) (domain.User, error) {
	return s.createFn(ctx, login, hash)
}

func (s *stubUserRepo) GetByLogin(ctx context.Context, login string) (domain.User, error) {
	return s.getFn(ctx, login)
}

type stubHasher struct {
	hashFn    func(password string) (string, error)
	compareFn func(hash, password string) error
}

func (s *stubHasher) Hash(password string) (string, error) {
	if s.hashFn != nil {
		return s.hashFn(password)
	}
	return "hashed:" + password, nil
}

func (s *stubHasher) Compare(hash, password string) error {
	if s.compareFn != nil {
		return s.compareFn(hash, password)
	}
	return nil
}

type stubTokenIssuer struct {
	genFn func(userID int64) (string, error)
}

func (s *stubTokenIssuer) Generate(userID int64) (string, error) {
	if s.genFn != nil {
		return s.genFn(userID)
	}
	return "jwt-token", nil
}

func TestNewAuthService_NilDeps(t *testing.T) {
	t.Parallel()

	_, err := service.NewAuthService(nil, &stubHasher{}, &stubTokenIssuer{})
	require.ErrorIs(t, err, service.ErrNilDependency)

	_, err = service.NewAuthService(&stubUserRepo{}, nil, &stubTokenIssuer{})
	require.ErrorIs(t, err, service.ErrNilDependency)

	_, err = service.NewAuthService(&stubUserRepo{}, &stubHasher{}, nil)
	require.ErrorIs(t, err, service.ErrNilDependency)
}

func TestAuthService_Register(t *testing.T) {
	t.Parallel()

	dbErr := errors.New("db unavailable")

	tests := []struct {
		name      string
		login     string
		password  string
		repo      *stubUserRepo
		hasher    *stubHasher
		tokens    *stubTokenIssuer
		wantToken string
		wantErrIs error
	}{
		{
			name:     "successful registration issues token",
			login:    "alice",
			password: "secret",
			repo: &stubUserRepo{
				createFn: func(ctx context.Context, login, hash string) (domain.User, error) {
					assert.Equal(t, "alice", login)
					assert.Equal(t, "hashed:secret", hash)
					return domain.User{ID: 10, Login: login, PasswordHash: hash}, nil
				},
			},
			hasher: &stubHasher{},
			tokens: &stubTokenIssuer{
				genFn: func(userID int64) (string, error) {
					assert.Equal(t, int64(10), userID)
					return "token-for-10", nil
				},
			},
			wantToken: "token-for-10",
		},
		{
			name:      "empty login returns ErrInvalidInput",
			login:     "   ",
			password:  "secret",
			repo:      &stubUserRepo{},
			hasher:    &stubHasher{},
			tokens:    &stubTokenIssuer{},
			wantErrIs: domain.ErrInvalidInput,
		},
		{
			name:      "empty password returns ErrInvalidInput",
			login:     "alice",
			password:  "",
			repo:      &stubUserRepo{},
			hasher:    &stubHasher{},
			tokens:    &stubTokenIssuer{},
			wantErrIs: domain.ErrInvalidInput,
		},
		{
			name:     "duplicate login propagates ErrUserAlreadyExists",
			login:    "alice",
			password: "secret",
			repo: &stubUserRepo{
				createFn: func(ctx context.Context, login, hash string) (domain.User, error) {
					return domain.User{}, domain.ErrUserAlreadyExists
				},
			},
			hasher:    &stubHasher{},
			tokens:    &stubTokenIssuer{},
			wantErrIs: domain.ErrUserAlreadyExists,
		},
		{
			name:     "hasher validation error propagates",
			login:    "alice",
			password: "secret",
			repo:     &stubUserRepo{},
			hasher: &stubHasher{
				hashFn: func(password string) (string, error) {
					return "", domain.ErrInvalidInput
				},
			},
			tokens:    &stubTokenIssuer{},
			wantErrIs: domain.ErrInvalidInput,
		},
		{
			name:     "unexpected storage error propagates",
			login:    "alice",
			password: "secret",
			repo: &stubUserRepo{
				createFn: func(ctx context.Context, login, hash string) (domain.User, error) {
					return domain.User{}, dbErr
				},
			},
			hasher:    &stubHasher{},
			tokens:    &stubTokenIssuer{},
			wantErrIs: dbErr,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			svc, err := service.NewAuthService(tc.repo, tc.hasher, tc.tokens)
			require.NoError(t, err)

			token, err := svc.Register(context.Background(), tc.login, tc.password)
			if tc.wantErrIs != nil {
				require.ErrorIs(t, err, tc.wantErrIs)
				assert.Empty(t, token)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.wantToken, token)
		})
	}
}

func TestAuthService_Login(t *testing.T) {
	t.Parallel()

	dbErr := errors.New("connection reset")

	tests := []struct {
		name      string
		login     string
		password  string
		repo      *stubUserRepo
		hasher    *stubHasher
		wantToken string
		wantErrIs error
	}{
		{
			name:     "successful login returns token",
			login:    "alice",
			password: "secret",
			repo: &stubUserRepo{
				getFn: func(ctx context.Context, login string) (domain.User, error) {
					return domain.User{ID: 7, Login: login, PasswordHash: "stored-hash"}, nil
				},
			},
			hasher: &stubHasher{
				compareFn: func(hash, password string) error {
					assert.Equal(t, "stored-hash", hash)
					assert.Equal(t, "secret", password)
					return nil
				},
			},
			wantToken: "jwt-token",
		},
		{
			name:      "empty credentials returns ErrInvalidInput",
			login:     "",
			password:  "secret",
			repo:      &stubUserRepo{},
			hasher:    &stubHasher{},
			wantErrIs: domain.ErrInvalidInput,
		},
		{
			name:     "unknown login returns ErrInvalidCredentials even if Compare returns nil",
			login:    "unknown",
			password: "secret",
			repo: &stubUserRepo{
				getFn: func(ctx context.Context, login string) (domain.User, error) {
					return domain.User{}, domain.ErrUserNotFound
				},
			},
			hasher:    &stubHasher{},
			wantErrIs: domain.ErrInvalidCredentials,
		},
		{
			name:     "wrong password returns ErrInvalidCredentials",
			login:    "alice",
			password: "wrong",
			repo: &stubUserRepo{
				getFn: func(ctx context.Context, login string) (domain.User, error) {
					return domain.User{ID: 7, Login: login, PasswordHash: "stored-hash"}, nil
				},
			},
			hasher: &stubHasher{
				compareFn: func(hash, password string) error {
					return domain.ErrInvalidCredentials
				},
			},
			wantErrIs: domain.ErrInvalidCredentials,
		},
		{
			name:     "unexpected storage error propagates",
			login:    "alice",
			password: "secret",
			repo: &stubUserRepo{
				getFn: func(ctx context.Context, login string) (domain.User, error) {
					return domain.User{}, dbErr
				},
			},
			hasher:    &stubHasher{},
			wantErrIs: dbErr,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			svc, err := service.NewAuthService(tc.repo, tc.hasher, &stubTokenIssuer{})
			require.NoError(t, err)

			token, err := svc.Login(context.Background(), tc.login, tc.password)
			if tc.wantErrIs != nil {
				require.ErrorIs(t, err, tc.wantErrIs)
				assert.Empty(t, token)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.wantToken, token)
		})
	}

	t.Run("unknown login compares password against dummy hash", func(t *testing.T) {
		t.Parallel()

		compareCalled := 0
		var comparedHash string
		var comparedPassword string

		svc, err := service.NewAuthService(
			&stubUserRepo{
				getFn: func(ctx context.Context, login string) (domain.User, error) {
					return domain.User{}, domain.ErrUserNotFound
				},
			},
			&stubHasher{
				compareFn: func(hash, password string) error {
					compareCalled++
					comparedHash = hash
					comparedPassword = password
					return domain.ErrInvalidCredentials
				},
			},
			&stubTokenIssuer{},
		)
		require.NoError(t, err)

		for range 2 {
			token, loginErr := svc.Login(context.Background(), "missing", "secret")
			require.ErrorIs(t, loginErr, domain.ErrInvalidCredentials)
			assert.Empty(t, token)
		}

		assert.Equal(t, 2, compareCalled)
		assert.NotEmpty(t, comparedHash)
		assert.Equal(t, "secret", comparedPassword)
	})

	t.Run("unknown login with real BcryptHasher returns ErrInvalidCredentials", func(t *testing.T) {
		t.Parallel()

		svc, err := service.NewAuthService(
			&stubUserRepo{
				getFn: func(ctx context.Context, login string) (domain.User, error) {
					return domain.User{}, domain.ErrUserNotFound
				},
			},
			auth.NewBcryptHasher(bcrypt.MinCost),
			&stubTokenIssuer{},
		)
		require.NoError(t, err)

		token, loginErr := svc.Login(context.Background(), "missing", "secret")
		require.ErrorIs(t, loginErr, domain.ErrInvalidCredentials)
		assert.Empty(t, token)
	})
}
