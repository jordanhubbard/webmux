package auth

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

func testService(t *testing.T) (*Service, *storage.Store) {
	t.Helper()
	defaults := t.TempDir()
	if err := os.WriteFile(filepath.Join(defaults, "auth.yaml"), []byte("auth:\n  mode: local\n  users:\n    - username: owner\n      password_hash: salted-fixture-generation\n      admin: true\n  custom: preserve\n"), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(t.TempDir(), defaults)
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(store, "")
	if err != nil {
		t.Fatal(err)
	}
	return service, store
}

func TestTokensSurviveRestartAndEnforceExpiryAndAlgorithm(t *testing.T) {
	s, store := testService(t)
	now := time.Unix(1800000000, 0)
	s.now = func() time.Time { return now }
	token, err := s.Sign("owner")
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := New(store, "")
	if err != nil {
		t.Fatal(err)
	}
	restarted.now = s.now
	if user, err := restarted.Verify(token); err != nil || user != "owner" {
		t.Fatalf("token lost on restart: %s %v", user, err)
	}
	config, err := LoadConfig(store)
	if err != nil {
		t.Fatal(err)
	}
	if len(config.Auth.JWTSecret) != 64 || config.Auth.Extra["custom"] != "preserve" {
		t.Fatal("secret not persisted or unknown config lost")
	}
	now = now.Add(TokenTTL)
	if _, err := restarted.Verify(token); err == nil {
		t.Fatal("expired token accepted")
	}
	for _, method := range []jwt.SigningMethod{jwt.SigningMethodHS384, jwt.SigningMethodHS512} {
		wrong, err := jwt.NewWithClaims(method, jwt.RegisteredClaims{Subject: "owner", ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour))}).SignedString(s.secret)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := restarted.Verify(wrong); err == nil {
			t.Fatal("unexpected signing algorithm accepted")
		}
	}
	noExpiry, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{Subject: "owner"}).SignedString(s.secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.Verify(noExpiry); err == nil {
		t.Fatal("non-expiring token accepted")
	}
	if _, err := restarted.Verify(token + "corrupted"); err == nil {
		t.Fatal("invalid signature accepted")
	}
}

func TestTicketSingleUseUnderConcurrencyAndExpiry(t *testing.T) {
	s, _ := testService(t)
	now := time.Now()
	s.now = func() time.Time { return now }
	ticket, err := s.IssueTicket("owner")
	if err != nil {
		t.Fatal(err)
	}
	var successes atomic.Int32
	var workers sync.WaitGroup
	for range 50 {
		workers.Go(func() {
			if username, ok := s.ConsumeTicket(ticket); ok {
				if username != "owner" {
					t.Errorf("wrong owner: %s", username)
				}
				successes.Add(1)
			}
		})
	}
	workers.Wait()
	if successes.Load() != 1 {
		t.Fatalf("ticket consumed %d times", successes.Load())
	}
	expiring, err := s.IssueTicket("owner")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(TicketTTL)
	if _, ok := s.ConsumeTicket(expiring); ok {
		t.Fatal("expired ticket accepted")
	}
}

func TestLegacyAdminResolution(t *testing.T) {
	users := []User{{Username: "first"}, {Username: "second"}}
	if !IsAdmin(users, "first") || IsAdmin(users, "second") {
		t.Fatal("legacy owner resolution failed")
	}
	users[1].Admin = true
	if IsAdmin(users, "first") || !IsAdmin(users, "second") {
		t.Fatal("explicit admin resolution failed")
	}
}

func TestPasswordHashAndMalformedParameters(t *testing.T) {
	hash, err := HashPassword("unicode-🔐-password")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := VerifyPassword(hash, "unicode-🔐-password"); err != nil || !ok {
		t.Fatalf("password mismatch: %v", err)
	}
	if ok, err := VerifyPassword(hash, "wrong"); err != nil || ok {
		t.Fatalf("incorrect password accepted: %v", err)
	}
	for _, invalid := range []string{
		"", "$argon2id$v=19$m=0,t=0,p=0$c2FsdA$YWJj",
		"$argon2id$v=19$m=4294967295,t=3,p=4$c2FsdA$YWJj",
		"$argon2id$v=19$m=65536,t=3,p=256$c2FsdA$YWJj",
		"$argon2id$v=16$m=65536,t=3,p=4$c2FsdA$YWJj",
	} {
		if ok, err := VerifyPassword(invalid, "test"); err == nil || ok {
			t.Errorf("malformed hash accepted: %s", invalid)
		}
	}
}

func TestCredentialGenerationRefreshCannotUpgradeLegacyOrRecreatedAccount(t *testing.T) {
	s, store := testService(t)
	if e := storage.UpdateConfig(store, "auth.yaml", func(c *Config) error {
		c.Auth.Users = []User{{Username: "owner", PasswordHash: "salted-original-generation", Admin: true}}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	current, e := s.Sign("owner")
	if e != nil {
		t.Fatal(e)
	}
	expected := AccountGeneration("owner", "salted-original-generation")
	if got, e := s.Generation(current); e != nil || got != expected {
		t.Fatal("unbound authenticated session", e)
	}
	legacy, e := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{Subject: "owner", ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}).SignedString(s.secret)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := s.Verify(legacy); e == nil {
		t.Fatal("username-only legacy bearer retained local account authority")
	}
	if _, e = s.Generation(legacy); e == nil {
		t.Fatal("legacy credential authority accepted")
	}
	if _, e = s.Refresh(legacy); e == nil {
		t.Fatal("refresh upgraded unauthenticated account generation")
	}
	if e = storage.UpdateConfig(store, "auth.yaml", func(c *Config) error { c.Auth.Users[0].PasswordHash = "salted-recreated-generation"; return nil }); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Refresh(current); e == nil {
		t.Fatal("recreated account inherited token refresh")
	}
	fresh, e := s.Sign("owner")
	if e != nil {
		t.Fatal(e)
	}
	if got, e := s.Generation(fresh); e != nil || got == expected {
		t.Fatal("new account failed to get independent generation", e)
	}
}

func TestTicketsAndNewAdmissionsAreFencedByAccountGeneration(t *testing.T) {
	s, store := testService(t)
	current, e := s.Sign("owner")
	if e != nil {
		t.Fatal(e)
	}
	generation, e := s.Generation(current)
	if e != nil {
		t.Fatal(e)
	}
	ticket, e := s.IssueTicket("owner", generation)
	if e != nil {
		t.Fatal(e)
	}
	if e = storage.UpdateConfig(store, "auth.yaml", func(c *Config) error { c.Auth.Users[0].PasswordHash = "new-independent-generation"; return nil }); e != nil {
		t.Fatal(e)
	}
	if _, ok := s.ConsumeTicket(ticket); ok {
		t.Fatal("pre-reset ticket authenticated a recreated account")
	}
	if _, e = s.IssueTicket("owner", generation); e == nil {
		t.Fatal("prior session admitted a new-generation ticket")
	}
	if _, e = s.Verify(current); e == nil {
		t.Fatal("stale login retained account access")
	}
	fresh, e := s.IssueTicket("owner")
	if e != nil {
		t.Fatal(e)
	}
	if user, ok := s.ConsumeTicket(fresh); !ok || user != "owner" {
		t.Fatal("fresh generation admission failed")
	}
}

func TestConfiguredLoginLifetimeReloadRefreshAndRestart(t *testing.T) {
	s, store := testService(t)
	now := time.Unix(1800000000, 0)
	s.now = func() time.Time { return now }
	setLifetime := func(value any) {
		t.Helper()
		if err := store.WriteConfig("app.yaml", map[string]any{"app": map[string]any{"login_lifetime_minutes": value}}); err != nil {
			t.Fatal(err)
		}
	}
	setLifetime(60)
	original, err := s.Sign("owner")
	if err != nil {
		t.Fatal(err)
	}
	claims, err := s.claims(original)
	if err != nil || !claims.ExpiresAt.Time.Equal(now.Add(time.Hour)) {
		t.Fatalf("configured expiry: %+v %v", claims, err)
	}
	setLifetime(120)
	now = now.Add(10 * time.Minute)
	refreshed, err := s.Refresh(original)
	if err != nil {
		t.Fatal(err)
	}
	claims, err = s.claims(refreshed)
	if err != nil || !claims.ExpiresAt.Time.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("runtime refresh expiry: %+v %v", claims, err)
	}
	restarted, err := New(store, "")
	if err != nil {
		t.Fatal(err)
	}
	restarted.now = s.now
	minted, err := restarted.Sign("owner")
	if err != nil {
		t.Fatal(err)
	}
	claims, err = restarted.claims(minted)
	if err != nil || !claims.ExpiresAt.Time.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("persisted expiry: %+v %v", claims, err)
	}
	now = now.Add(50 * time.Minute)
	if _, err := restarted.Verify(original); err == nil {
		t.Fatal("policy change extended original signed expiry")
	}
	if _, err := restarted.Verify(refreshed); err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.Refresh(original); err == nil {
		t.Fatal("expired login refreshed")
	}
	setLifetime(0)
	if _, err := restarted.Sign("owner"); err == nil {
		t.Fatal("invalid policy silently minted a token")
	}
}
