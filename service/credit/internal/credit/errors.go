package credit

import (
	"errors"
	"fmt"
)

// InsufficientCreditError is returned when an operation would take the
// available balance below zero. It is a domain error, not a database error, so
// the HTTP layer maps it to 409 INSUFFICIENT_CREDIT.
type InsufficientCreditError struct {
	Available string
	Required  string
}

func (e *InsufficientCreditError) Error() string {
	return fmt.Sprintf("insufficient credit: available %s, required %s", e.Available, e.Required)
}

// ErrInconsistentAccount means the account's available_amount and its active
// grants disagree. This should never happen through the service APIs; it is
// surfaced as an internal error instead of silently over/under spending.
var ErrInconsistentAccount = errors.New("credit: account balance and grants are inconsistent")
