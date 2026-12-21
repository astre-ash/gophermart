// Package accrual provides an HTTP client for querying order loyalty calculation
// statuses and accruals from the external accrual system.
package accrual

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/astre-ash/gophermart/internal/domain"
)

const (
	defaultRequestTimeout = 5 * time.Second
	defaultRetryAfter     = 60 * time.Second
	maxErrorBodyBytes     = 4096
)

var (
	// ErrEmptyBaseURL is returned when constructing a Client with an empty base URL.
	ErrEmptyBaseURL = errors.New("accrual base URL cannot be empty")

	// ErrOrderNotRegistered indicates that the accrual system returned HTTP 204 for the order.
	ErrOrderNotRegistered = errors.New("order is not registered in accrual system")

	// ErrRateLimited indicates that the accrual system returned HTTP 429 Too Many Requests.
	ErrRateLimited = errors.New("accrual system rate limit exceeded")
)

// RateLimitError carries the delay specified by the accrual system in its Retry-After header.
type RateLimitError struct {
	RetryAfter time.Duration
}

// Error implements the error interface.
func (e *RateLimitError) Error() string {
	return fmt.Sprintf("%s: retry after %s", ErrRateLimited, e.RetryAfter)
}

// Unwrap supports errors.Is checks against ErrRateLimited.
func (e *RateLimitError) Unwrap() error {
	return ErrRateLimited
}

// OrderAccrual represents a parsed order calculation response from the accrual service.
type OrderAccrual struct {
	Order   string
	Status  domain.OrderStatus
	Accrual *decimal.Decimal
}

type apiResponse struct {
	Order   string           `json:"order"`
	Status  string           `json:"status"`
	Accrual *decimal.Decimal `json:"accrual,omitempty"`
}

// Client queries the external accrual system over HTTP.
type Client struct {
	baseURL    string
	httpClient *http.Client
	now        func() time.Time
}

// NewClient creates a new accrual HTTP client targeting baseURL.
// If timeout is non-positive, a 5-second timeout is applied.
func NewClient(baseURL string, timeout time.Duration) (*Client, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		return nil, ErrEmptyBaseURL
	}

	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}

	return &Client{
		baseURL: trimmed,
		httpClient: &http.Client{
			Timeout: timeout,
		},
		now: time.Now,
	}, nil
}

// GetOrderAccrual fetches the calculation status and optional accrual for orderNumber
// via GET /api/orders/{number}.
func (c *Client) GetOrderAccrual(ctx context.Context, orderNumber string) (OrderAccrual, error) {
	endpoint := fmt.Sprintf("%s/api/orders/%s", c.baseURL, url.PathEscape(orderNumber))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return OrderAccrual{}, fmt.Errorf("build accrual request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return OrderAccrual{}, fmt.Errorf("execute accrual request: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodyBytes))
		_ = resp.Body.Close()
	}()

	switch resp.StatusCode {
	case http.StatusOK:
		var payload apiResponse
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
			return OrderAccrual{}, fmt.Errorf("decode accrual response: %w", err)
		}

		status, err := mapStatus(payload.Status)
		if err != nil {
			return OrderAccrual{}, err
		}

		return OrderAccrual{
			Order:   payload.Order,
			Status:  status,
			Accrual: payload.Accrual,
		}, nil

	case http.StatusNoContent:
		return OrderAccrual{}, ErrOrderNotRegistered

	case http.StatusTooManyRequests:
		retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"), c.now())
		return OrderAccrual{}, &RateLimitError{RetryAfter: retryAfter}

	default:
		return OrderAccrual{}, fmt.Errorf("unexpected accrual status %d", resp.StatusCode)
	}
}

func mapStatus(external string) (domain.OrderStatus, error) {
	switch external {
	case "REGISTERED", "PROCESSING":
		return domain.OrderStatusProcessing, nil

	case "INVALID":
		return domain.OrderStatusInvalid, nil

	case "PROCESSED":
		return domain.OrderStatusProcessed, nil

	default:
		return "", fmt.Errorf("unknown accrual status %q", external)
	}
}

func parseRetryAfter(header string, now time.Time) time.Duration {
	val := strings.TrimSpace(header)
	if val == "" {
		return defaultRetryAfter
	}

	if seconds, err := strconv.Atoi(val); err == nil {
		if seconds <= 0 {
			return defaultRetryAfter
		}
		return time.Duration(seconds) * time.Second
	}

	if retryAt, err := http.ParseTime(val); err == nil {
		delay := retryAt.Sub(now)
		if delay <= 0 {
			return defaultRetryAfter
		}
		return delay
	}

	return defaultRetryAfter
}
