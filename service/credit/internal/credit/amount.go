package credit

import (
	"fmt"
	"regexp"
	"strings"
)

// amountPattern accepts a non-negative decimal string with at most 16 integer
// digits and 4 fractional digits, matching numeric(20,4). Scientific notation,
// signs and digit separators are rejected so no float ever enters the domain.
var amountPattern = regexp.MustCompile(`^([0-9]{1,16})(?:\.([0-9]{1,4}))?$`)

// NormalizeAmount validates a decimal string and returns its canonical
// 4-decimal form (e.g. "100" -> "100.0000"). It never uses floating point.
func NormalizeAmount(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	matches := amountPattern.FindStringSubmatch(trimmed)
	if matches == nil {
		return "", fmt.Errorf("amount must be a decimal string with at most 16 integer and 4 fractional digits")
	}

	whole := strings.TrimLeft(matches[1], "0")
	if whole == "" {
		whole = "0"
	}
	fraction := matches[2]
	for len(fraction) < 4 {
		fraction += "0"
	}
	return whole + "." + fraction, nil
}

// IsZeroAmount reports whether canonical is zero. Callers must pass a value
// returned by NormalizeAmount.
func IsZeroAmount(canonical string) bool {
	return canonical == "0.0000"
}
