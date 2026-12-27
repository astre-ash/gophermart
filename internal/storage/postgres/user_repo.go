package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/astre-ash/gophermart/internal/domain"
)

const pgUniqueViolationCode = "23505"

// UserRepository implements PostgreSQL persistence for user accounts.
type UserRepository struct {
	pool *pgxpool.Pool
}

// NewUserRepository creates a UserRepository backed by the provided pgx connection pool.
func NewUserRepository(pool *pgxpool.Pool) (*UserRepository, error) {
	if pool == nil {
		return nil, ErrNilPool
	}
	return &UserRepository{pool: pool}, nil
}

// CreateUser persists a new user with the given unique login and bcrypt password hash.
// It returns domain.ErrUserAlreadyExists when the login is already registered.
func (r *UserRepository) CreateUser(ctx context.Context, login, passwordHash string) (domain.User, error) {
	const query = `
		INSERT INTO users (login, password_hash)
		VALUES ($1, $2)
		RETURNING id, login, password_hash, balance::text, withdrawn::text, created_at
	`

	user, err := scanUser(r.pool.QueryRow(ctx, query, login, passwordHash))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode {
			return domain.User{}, domain.ErrUserAlreadyExists
		}
		return domain.User{}, fmt.Errorf("insert user: %w", err)
	}

	return user, nil
}

// GetByLogin retrieves a user record by its unique login.
// It returns domain.ErrUserNotFound if no matching user exists.
func (r *UserRepository) GetByLogin(ctx context.Context, login string) (domain.User, error) {
	const query = `
		SELECT id, login, password_hash, balance::text, withdrawn::text, created_at
		FROM users
		WHERE login = $1
	`

	user, err := scanUser(r.pool.QueryRow(ctx, query, login))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.User{}, domain.ErrUserNotFound
		}
		return domain.User{}, fmt.Errorf("select user by login: %w", err)
	}

	return user, nil
}

func scanUser(row pgx.Row) (domain.User, error) {
	var (
		id           int64
		login        string
		passwordHash string
		balanceStr   string
		withdrawnStr string
		createdAt    time.Time
	)

	if err := row.Scan(&id, &login, &passwordHash, &balanceStr, &withdrawnStr, &createdAt); err != nil {
		return domain.User{}, err
	}

	balance, err := decimal.NewFromString(balanceStr)
	if err != nil {
		return domain.User{}, fmt.Errorf("parse user balance %q: %w", balanceStr, err)
	}

	withdrawn, err := decimal.NewFromString(withdrawnStr)
	if err != nil {
		return domain.User{}, fmt.Errorf("parse user withdrawn %q: %w", withdrawnStr, err)
	}

	return domain.User{
		ID:           id,
		Login:        login,
		PasswordHash: passwordHash,
		Balance:      balance,
		Withdrawn:    withdrawn,
		CreatedAt:    createdAt,
	}, nil
}
