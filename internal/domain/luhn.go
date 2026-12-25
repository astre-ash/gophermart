package domain

// ValidateOrderNumber verifies that number contains at least two ASCII digits
// and satisfies the Luhn checksum algorithm.
// It returns ErrInvalidOrderNumber when validation fails.
func ValidateOrderNumber(number string) error {
	if !IsValidLuhn(number) {
		return ErrInvalidOrderNumber
	}
	return nil
}

// IsValidLuhn reports whether s is an ASCII digit string of length >= 2
// that passes the Luhn modulo-10 checksum.
func IsValidLuhn(s string) bool {
	if len(s) < 2 {
		return false
	}

	sum := 0
	double := false

	for i := len(s) - 1; i >= 0; i-- {
		ch := s[i]
		if ch < '0' || ch > '9' {
			return false
		}

		digit := int(ch - '0')
		if double {
			digit *= 2
			if digit > 9 {
				digit -= 9
			}
		}

		sum += digit
		double = !double
	}

	return sum%10 == 0
}
