package config

import "testing"

func TestIdleTimeoutMinutes(t *testing.T) {
	for _, ok := range []any{nil, 0, 1, 30, float64(480), int64(10080), uint64(5)} {
		if _, err := IdleTimeoutMinutes(ok); err != nil {
			t.Fatalf("%v rejected: %v", ok, err)
		}
	}
	for _, bad := range []any{-1, 1.5, float64(10081), "30", true, []any{}, map[string]any{}} {
		if _, err := IdleTimeoutMinutes(bad); err == nil {
			t.Fatalf("%#v accepted", bad)
		}
	}
}

func TestIdleTimeoutPersistsAndDefaultsToNever(t *testing.T) {
	base, err := Normalize(Document{App: Object{}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := AsObject(base.App["ui"])["idle_timeout_minutes"]; got != 0 {
		t.Fatalf("default = %v, want 0 (Never)", got)
	}
	updated, err := Update(base, Object{"ui": Object{"idle_timeout_minutes": float64(45)}})
	if err != nil {
		t.Fatal(err)
	}
	normalized, err := Normalize(updated, false)
	if err != nil || AsObject(normalized.App["ui"])["idle_timeout_minutes"] != 45 {
		t.Fatalf("saved = %+v, %v", normalized.App["ui"], err)
	}
	// An unrelated ui update must keep the saved timeout.
	kept, err := Update(updated, Object{"ui": Object{"default_pane": "terminals"}})
	if err != nil {
		t.Fatal(err)
	}
	normalized, _ = Normalize(kept, false)
	if AsObject(normalized.App["ui"])["idle_timeout_minutes"] != 45 {
		t.Fatalf("unrelated update lost timeout: %+v", normalized.App["ui"])
	}
	if _, err := Update(base, Object{"ui": Object{"idle_timeout_minutes": -5}}); err == nil {
		t.Fatal("negative timeout accepted")
	}
	if _, err := Update(base, Object{"ui": Object{"idle_timeout_minutes": "never"}}); err == nil {
		t.Fatal("string timeout accepted")
	}
}
