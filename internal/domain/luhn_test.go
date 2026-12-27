package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/astre-ash/gophermart/internal/domain"
)

func TestIsValidLuhn(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		number string
		want   bool
	}{
		{name: "valid TZ order 12345678903", number: "12345678903", want: true},
		{name: "valid TZ order 9278923470", number: "9278923470", want: true},
		{name: "valid TZ order 2377225624", number: "2377225624", want: true},
		{name: "valid 2-digit number", number: "42", want: true},
		{name: "valid arbitrary long number (>uint64)", number: "12345678901234567890123456789012345678902", want: true},
		{name: "invalid checksum", number: "12345678904", want: false},
		{name: "empty string", number: "", want: false},
		{name: "single digit", number: "0", want: false},
		{name: "contains letters", number: "12345a", want: false},
		{name: "contains whitespace", number: "12345678903 ", want: false},
		{name: "contains non-ASCII unicode digits", number: "١٢٣", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.want, domain.IsValidLuhn(tc.number))

			err := domain.ValidateOrderNumber(tc.number)
			if tc.want {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, domain.ErrInvalidOrderNumber)
			}
		})
	}
}
