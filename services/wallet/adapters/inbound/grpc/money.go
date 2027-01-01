package handler

import (
	"errors"
	"strconv"
	"strings"
)

// parseINRToPaise converts an INR decimal string into integer paise.
// Examples: "100" -> 10000, "100.50" -> 10050.
func parseINRToPaise(value string) (int64, error) {
	value = strings.TrimSpace(value)

	if value == "" || strings.HasPrefix(value, "-") || strings.HasPrefix(value, "+") {
		return 0, errors.New("invalid INR amount")
	}

	parts := strings.Split(value, ".")
	if len(parts) > 2 || parts[0] == "" {
		return 0, errors.New("invalid INR amount")
	}

	rupees, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || rupees < 0 {
		return 0, errors.New("invalid rupee amount")
	}

	var paise int64

	if len(parts) == 2 {
		fraction := parts[1]

		if len(fraction) == 0 || len(fraction) > 2 {
			return 0, errors.New("amount must have at most two decimal places")
		}

		if len(fraction) == 1 {
			fraction += "0"
		}

		paise, err = strconv.ParseInt(fraction, 10, 64)
		if err != nil {
			return 0, errors.New("invalid paise amount")
		}
	}

	const maxInt64 = int64(1<<63 - 1)

	if rupees > (maxInt64-paise)/100 {
		return 0, errors.New("amount is too large")
	}

	amount := rupees*100 + paise

	if amount <= 0 {
		return 0, errors.New("amount must be greater than zero")
	}

	return amount, nil
}
