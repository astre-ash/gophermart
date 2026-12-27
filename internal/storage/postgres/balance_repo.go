package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/astre-ash/gophermart/internal/domain"
)

const rollbackTimeout = 3 * time.Second

// BalanceRepository implements PostgreSQL persistence for user balances and withdrawals.
type BalanceRepository struct {
	pool *pgxpool.Pool
}

// NewBalanceRepository creates a BalanceRepository backed by the provided pgx connection pool.
func NewBalanceRepository(pool *pgxpool.Pool) (*BalanceRepository, error) {
	if pool == nil {
		return nil, ErrNilPool
	}
	return &BalanceRepository{pool: pool}, nil
}

// GetBalance returns the current loyalty points balance and total withdrawn points for userID.
func (r *BalanceRepository) GetBalance(ctx context.Context, userID int64) (domain.Balance, error) {
	const query = `
		SELECT balance::text, withdrawn::text
		FROM users
		WHERE id = $1
	`

	var balanceStr, withdrawnStr string
	if err := r.pool.QueryRow(ctx, query, userID).Scan(&balanceStr, &withdrawnStr); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Balance{}, domain.ErrUserNotFound
		}
		return domain.Balance{}, fmt.Errorf("select user balance: %w", err)
	}

	current, err := decimal.NewFromString(balanceStr)
	if err != nil {
		return domain.Balance{}, fmt.Errorf("parse balance %q: %w", balanceStr, err)
	}

	withdrawn, err := decimal.NewFromString(withdrawnStr)
	if err != nil {
		return domain.Balance{}, fmt.Errorf("parse withdrawn %q: %w", withdrawnStr, err)
	}

	return domain.Balance{
		Current:   current,
		Withdrawn: withdrawn,
	}, nil
}

// Withdraw atomically deducts amount from userID's balance and records a withdrawal entry.
// It locks the user row with SELECT ... FOR UPDATE to prevent race conditions and negative balances.
func (r *BalanceRepository) Withdraw(ctx context.Context, userID int64, orderNumber string, amount decimal.Decimal) error {
	if !amount.IsPositive() {
		return domain.ErrInvalidAmount
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin withdrawal tx: %w", err)
	}

	defer func() {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		_ = tx.Rollback(rbCtx)
	}()

	const lockBalanceQuery = `
		SELECT balance::text
		FROM users
		WHERE id = $1
		FOR UPDATE
	`

	var balanceStr string
	if err := tx.QueryRow(ctx, lockBalanceQuery, userID).Scan(&balanceStr); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrUserNotFound
		}
		return fmt.Errorf("lock user balance: %w", err)
	}

	balance, err := decimal.NewFromString(balanceStr)
	if err != nil {
		return fmt.Errorf("parse locked balance %q: %w", balanceStr, err)
	}

	if balance.LessThan(amount) {
		return domain.ErrInsufficientFunds
	}

	const updateBalanceQuery = `
		UPDATE users
		SET balance = balance - $1::numeric,
		    withdrawn = withdrawn + $1::numeric
		WHERE id = $2
	`
	if _, err := tx.Exec(ctx, updateBalanceQuery, amount.String(), userID); err != nil {
		return fmt.Errorf("update user balance: %w", err)
	}

	const insertWithdrawalQuery = `
		INSERT INTO withdrawals (user_id, order_number, amount)
		VALUES ($1, $2, $3::numeric)
	`
	if _, err := tx.Exec(ctx, insertWithdrawalQuery, userID, orderNumber, amount.String()); err != nil {
		return fmt.Errorf("insert withdrawal: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit withdrawal tx: %w", err)
	}

	return nil
}

// GetWithdrawalsByUserID returns all withdrawals made by userID sorted from newest to oldest.
func (r *BalanceRepository) GetWithdrawalsByUserID(ctx context.Context, userID int64) ([]domain.Withdrawal, error) {
	const query = `
		SELECT id, user_id, order_number, amount::text, processed_at
		FROM withdrawals
		WHERE user_id = $1
		ORDER BY processed_at DESC
	`

	rows, err := r.pool.Query(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("query withdrawals: %w", err)
	}

	defer rows.Close()

	var withdrawals []domain.Withdrawal
	for rows.Next() {
		var (
			w         domain.Withdrawal
			amountStr string
		)
		if err := rows.Scan(&w.ID, &w.UserID, &w.OrderNumber, &amountStr, &w.ProcessedAt); err != nil {
			return nil, fmt.Errorf("scan withdrawal row: %w", err)
		}

		amount, err := decimal.NewFromString(amountStr)
		if err != nil {
			return nil, fmt.Errorf("parse withdrawal amount %q: %w", amountStr, err)
		}
		w.Amount = amount
		withdrawals = append(withdrawals, w)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate withdrawal rows: %w", err)
	}

	return withdrawals, nil
}
