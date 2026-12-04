package config

import (
	"math"
)

// MaxIdleTimeoutMinutes bounds the browser idle sign-out interval (one week).
const MaxIdleTimeoutMinutes = 7 * 24 * 60

// IdleTimeoutMinutes validates app.ui.idle_timeout_minutes: the minutes of
// browser inactivity before the browser signs itself out. 0 (or absent) means
// Never, which is the default and the behaviour before this setting existed.
// Only whole numbers from 0 to MaxIdleTimeoutMinutes are accepted. The value
// governs browser sign-out only; it never changes the login token lifetime or
// stops any terminal or agent session.
func IdleTimeoutMinutes(value any) (int, error) {
	if value == nil {
		return 0, nil
	}
	var number float64
	switch value := value.(type) {
	case int:
		number = float64(value)
	case int64:
		number = float64(value)
	case uint64:
		number = float64(value)
	case float64:
		number = value
	default:
		return 0, invalid("Invalid app.ui.idle_timeout_minutes: must be a whole number of minutes, or 0 for Never")
	}
	if math.IsNaN(number) || math.IsInf(number, 0) || math.Trunc(number) != number || number < 0 || number > MaxIdleTimeoutMinutes {
		return 0, invalid("Invalid app.ui.idle_timeout_minutes: must be a whole number of minutes from 1 to 10080, or 0 for Never")
	}
	return int(number), nil
}
