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

const (
	defaultPendingOrdersLimit = 100
	defaultRetryBaseDelay     = 2 * time.Second
	defaultMaxRetryDelay      = 60 * time.Second
)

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

// GetPendingOrders atomically selects and rotates up to limit eligible non-final orders
// (NEW or PROCESSING whose next_poll_at has arrived) in fair round-robin order.
func (r *OrderRepository) GetPendingOrders(ctx context.Context, limit int) ([]domain.Order, error) {
	if limit <= 0 {
		limit = defaultPendingOrdersLimit
	}

	const query = `
		WITH picked AS (
			SELECT number, poll_seq AS prev_poll_seq, uploaded_at
			FROM orders
			WHERE status IN ('NEW', 'PROCESSING')
			  AND next_poll_at <= NOW()
			ORDER BY poll_seq ASC, uploaded_at ASC, number ASC
			FOR UPDATE SKIP LOCKED
			LIMIT $1
		),
		ordered AS MATERIALIZED (
			SELECT number, prev_poll_seq, uploaded_at
			FROM picked
			ORDER BY prev_poll_seq ASC, uploaded_at ASC, number ASC
		),
		ranked AS MATERIALIZED (
			SELECT number, prev_poll_seq, uploaded_at, nextval('orders_poll_seq') AS next_poll_seq
			FROM ordered
		),
		updated AS (
			UPDATE orders o
			SET poll_seq = r.next_poll_seq
			FROM ranked r
			WHERE o.number = r.number
			RETURNING o.number, o.user_id, o.status, o.accrual::text, o.uploaded_at, r.prev_poll_seq
		)
		SELECT number, user_id, status, accrual, uploaded_at
		FROM updated
		ORDER BY prev_poll_seq ASC, uploaded_at ASC, number ASC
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

// ScheduleOrderRetry defers the next poll time for a non-final order using exponential backoff
// bounded by maxDelay, leaving finalized orders untouched.
func (r *OrderRepository) ScheduleOrderRetry(
	ctx context.Context,
	number string,
	baseDelay time.Duration,
	maxDelay time.Duration,
) error {
	if baseDelay <= 0 {
		baseDelay = defaultRetryBaseDelay
	}
	if maxDelay <= 0 {
		maxDelay = defaultMaxRetryDelay
	}
	if maxDelay < baseDelay {
		maxDelay = baseDelay
	}

	const query = `
		UPDATE orders
		SET poll_attempts = poll_attempts + 1,
		    next_poll_at = NOW() + make_interval(
		        secs => LEAST($3::double precision, $2::double precision * POWER(2::double precision, LEAST(poll_attempts, 20)))
		    )
		WHERE number = $1
		  AND status IN ('NEW', 'PROCESSING')
	`

	if _, err := r.pool.Exec(ctx, query, number, baseDelay.Seconds(), maxDelay.Seconds()); err != nil {
		return fmt.Errorf("schedule retry for order %s: %w", number, err)
	}

	return nil
}

// UpdateOrderAccrual atomically updates an order's status and optional accrual, resets polling
// backoff state, and credits the user's balance when transitioning into PROCESSED with positive accrual.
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
		SELECT user_id, status, poll_attempts
		FROM orders
		WHERE number = $1
		FOR UPDATE
	`

	var (
		userID        int64
		currentStatus string
		pollAttempts  int
	)
	if err := tx.QueryRow(ctx, lockOrderQuery, number).Scan(&userID, &currentStatus, &pollAttempts); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrOrderNotFound
		}
		return fmt.Errorf("lock order %s: %w", number, err)
	}

	current := domain.OrderStatus(currentStatus)
	if current.IsFinal() {
		return nil
	}
	if current == status && !status.IsFinal() && pollAttempts == 0 {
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
		    accrual = $2::numeric,
		    poll_attempts = 0,
		    next_poll_at = NOW()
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
