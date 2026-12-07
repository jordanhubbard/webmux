package config

import (
	"math"
	"testing"
)

func TestLoginLifetimeValidationAndUpdate(t *testing.T) {
	for _, value := range []any{nil, 1, int64(120), uint64(1440), float64(MaxLoginLifetimeMinutes)} {
		got, err := LoginLifetimeMinutes(value)
		if err != nil || got < 1 || got > MaxLoginLifetimeMinutes {
			t.Fatalf("%v: %d %v", value, got, err)
		}
	}
	for _, value := range []any{0, -1, 1.5, "60", true, math.NaN(), math.Inf(1), MaxLoginLifetimeMinutes + 1} {
		if _, err := LoginLifetimeMinutes(value); err == nil {
			t.Fatalf("accepted %v", value)
		}
		if _, err := Update(Document{App: Object{}}, Object{"login_lifetime_minutes": value}); err == nil {
			t.Fatalf("update accepted %v", value)
		}
	}
	raw := Document{App: Object{"name": "Kept", "custom": "preserved"}}
	normalized, err := Normalize(raw, false)
	if err != nil || normalized.App["login_lifetime_minutes"] != DefaultLoginLifetimeMinutes {
		t.Fatalf("legacy default: %+v %v", normalized, err)
	}
	updated, err := Update(raw, Object{"login_lifetime_minutes": 90})
	if err != nil || updated.App["login_lifetime_minutes"] != 90 || updated.App["custom"] != "preserved" || updated.App["name"] != "Kept" {
		t.Fatalf("update: %+v %v", updated, err)
	}
	if _, exists := raw.App["login_lifetime_minutes"]; exists {
		t.Fatal("update mutated input")
	}
}
