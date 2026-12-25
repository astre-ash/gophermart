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

const defaultPendingOrdersLimit = 100

// OrderRepository implements PostgreSQL persistence for customer orders.
type OrderRepository struct {
	pool *pgxpool.Pool
}

// NewOrderRepository creates an OrderRepository backed by the provided pgx connection pool.
func NewOrderRepository(pool *pgxpool.Pool) (*OrderRepository, error) {
	if pool == nil {
		return nil, ErrNilPool
	}
	return &OrderRepository{pool: pool}, nil
}

// CreateOrder saves a new order with status NEW for userID.
// If the order already exists, it returns domain.ErrOrderAlreadyUploaded when owned by userID,
// or domain.ErrOrderConflict when owned by another user.
func (r *OrderRepository) CreateOrder(ctx context.Context, userID int64, number string) (domain.Order, error) {
	const insertQuery = `
		INSERT INTO orders (number, user_id, status)
		VALUES ($1, $2, $3)
		ON CONFLICT (number) DO NOTHING
		RETURNING number, user_id, status, accrual::text, uploaded_at
	`

	order, err := scanOrder(r.pool.QueryRow(ctx, insertQuery, number, userID, string(domain.OrderStatusNew)))
	if err == nil {
		return order, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.Order{}, fmt.Errorf("insert order: %w", err)
	}

	const ownerQuery = `SELECT user_id FROM orders WHERE number = $1`
	var existingUserID int64
	if err := r.pool.QueryRow(ctx, ownerQuery, number).Scan(&existingUserID); err != nil {
		return domain.Order{}, fmt.Errorf("select conflicting order owner: %w", err)
	}

	if existingUserID == userID {
		return domain.Order{}, domain.ErrOrderAlreadyUploaded
	}
	return domain.Order{}, domain.ErrOrderConflict
}

// GetOrdersByUserID returns all orders uploaded by userID ordered from newest to oldest.
func (r *OrderRepository) GetOrdersByUserID(ctx context.Context, userID int64) ([]domain.Order, error) {
	const query = `
		SELECT number, user_id, status, accrual::text, uploaded_at
		FROM orders
		WHERE user_id = $1
		ORDER BY uploaded_at DESC
	`

	rows, err := r.pool.Query(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("query user orders: %w", err)
	}
	defer rows.Close()

	var orders []domain.Order
	for rows.Next() {
		order, err := scanOrder(rows)
		if err != nil {
			return nil, fmt.Errorf("scan order row: %w", err)
		}
		orders = append(orders, order)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate order rows: %w", err)
	}

	return orders, nil
}

// GetPendingOrders returns up to limit orders that are in non-final statuses (NEW or PROCESSING),
// ordered from oldest to newest.
func (r *OrderRepository) GetPendingOrders(ctx context.Context, limit int) ([]domain.Order, error) {
	if limit <= 0 {
		limit = defaultPendingOrdersLimit
	}

	const query = `
		SELECT number, user_id, status, accrual::text, uploaded_at
		FROM orders
		WHERE status IN ('NEW', 'PROCESSING')
		ORDER BY uploaded_at ASC
		LIMIT $1
	`

	rows, err := r.pool.Query(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("query pending orders: %w", err)
	}
	defer rows.Close()

	var orders []domain.Order
	for rows.Next() {
		order, err := scanOrder(rows)
		if err != nil {
			return nil, fmt.Errorf("scan pending order row: %w", err)
		}
		orders = append(orders, order)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pending order rows: %w", err)
	}

	return orders, nil
}

// UpdateOrderAccrual atomically updates an order's status and optional accrual,
// crediting the user's balance when the order transitions into PROCESSED with positive accrual.
// Finalized orders (INVALID or PROCESSED) are left unchanged to ensure idempotency.
func (r *OrderRepository) UpdateOrderAccrual(
	ctx context.Context,
	number string,
	status domain.OrderStatus,
	accrual *decimal.Decimal,
) error {
	if !status.IsValid() {
		return fmt.Errorf("%w: invalid order status %q", domain.ErrInvalidInput, status)
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin order accrual tx: %w", err)
	}
	defer func() {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		_ = tx.Rollback(rbCtx)
	}()

	const lockOrderQuery = `
		SELECT user_id, status
		FROM orders
		WHERE number = $1
		FOR UPDATE
	`

	var (
		userID        int64
		currentStatus string
	)
	if err := tx.QueryRow(ctx, lockOrderQuery, number).Scan(&userID, &currentStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrOrderNotFound
		}
		return fmt.Errorf("lock order %s: %w", number, err)
	}

	current := domain.OrderStatus(currentStatus)
	if current.IsFinal() {
		return nil
	}
	if current == status && !status.IsFinal() {
		return nil
	}

	var accrualArg *string
	if status == domain.OrderStatusProcessed && accrual != nil && accrual.IsPositive() {
		val := accrual.String()
		accrualArg = &val
	}

	const updateOrderQuery = `
		UPDATE orders
		SET status = $1,
		    accrual = $2::numeric
		WHERE number = $3
	`
	if _, err := tx.Exec(ctx, updateOrderQuery, string(status), accrualArg, number); err != nil {
		return fmt.Errorf("update order %s: %w", number, err)
	}

	if accrualArg != nil {
		const creditBalanceQuery = `
			UPDATE users
			SET balance = balance + $1::numeric
			WHERE id = $2
		`
		if _, err := tx.Exec(ctx, creditBalanceQuery, *accrualArg, userID); err != nil {
			return fmt.Errorf("credit balance for user %d: %w", userID, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit order accrual tx: %w", err)
	}

	return nil
}

func scanOrder(row pgx.Row) (domain.Order, error) {
	var (
		number     string
		userID     int64
		statusStr  string
		accrualStr *string
		uploadedAt time.Time
	)

	if err := row.Scan(&number, &userID, &statusStr, &accrualStr, &uploadedAt); err != nil {
		return domain.Order{}, err
	}

	var accrual *decimal.Decimal
	if accrualStr != nil {
		val, err := decimal.NewFromString(*accrualStr)
		if err != nil {
			return domain.Order{}, fmt.Errorf("parse order accrual %q: %w", *accrualStr, err)
		}
		accrual = &val
	}

	return domain.Order{
		Number:     number,
		UserID:     userID,
		Status:     domain.OrderStatus(statusStr),
		Accrual:    accrual,
		UploadedAt: uploadedAt,
	}, nil
}
