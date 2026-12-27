// Package domain defines the core business entities, value types, and domain errors
// for the Gophermart loyalty system, independent of transport and storage layers.
package domain

import "errors"

var (
	// ErrInvalidInput indicates that user-supplied request data failed basic validation.
	ErrInvalidInput = errors.New("invalid input")

	// ErrUserAlreadyExists indicates that a user with the given login is already registered.
	ErrUserAlreadyExists = errors.New("user already exists")

	// ErrUserNotFound indicates that no user exists for the specified lookup key.
	ErrUserNotFound = errors.New("user not found")

	// ErrInvalidCredentials indicates that the provided login or password is incorrect.
	ErrInvalidCredentials = errors.New("invalid login or password")

	// ErrUnauthenticated indicates that the request lacks valid authentication credentials.
	ErrUnauthenticated = errors.New("user is not authenticated")

	// ErrInvalidOrderNumber indicates that an order number failed format or Luhn validation.
	ErrInvalidOrderNumber = errors.New("invalid order number")

	// ErrOrderAlreadyUploaded indicates that the order was already uploaded by the same user.
	ErrOrderAlreadyUploaded = errors.New("order already uploaded by current user")

	// ErrOrderConflict indicates that the order was already uploaded by another user.
	ErrOrderConflict = errors.New("order already uploaded by another user")

	// ErrOrderNotFound indicates that the order does not exist.
	ErrOrderNotFound = errors.New("order not found")

	// ErrInsufficientFunds indicates that the user's balance is too low for the requested withdrawal.
	ErrInsufficientFunds = errors.New("insufficient funds")

	// ErrInvalidAmount indicates that a monetary or point amount is invalid (for example, non-positive).
	ErrInvalidAmount = errors.New("invalid amount")
)
