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
