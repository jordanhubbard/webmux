package config

import "math"

const DefaultLoginLifetimeMinutes = 8 * 60
const MaxLoginLifetimeMinutes = 365 * 24 * 60

// LoginLifetimeMinutes is the signed login lifetime, separate from browser idle
// sign-out. Every token retains an expiry; missing legacy settings use the default.
func LoginLifetimeMinutes(value any) (int, error) {
	if value == nil {
		return DefaultLoginLifetimeMinutes, nil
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
		return 0, invalid("Invalid app.login_lifetime_minutes: use whole minutes from 1 to 525600")
	}
	if math.IsNaN(number) || math.IsInf(number, 0) || math.Trunc(number) != number || number < 1 || number > MaxLoginLifetimeMinutes {
		return 0, invalid("Invalid app.login_lifetime_minutes: use whole minutes from 1 to 525600")
	}
	return int(number), nil
}
