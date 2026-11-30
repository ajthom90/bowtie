package store_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/ajthom90/bowtie/server/internal/store"
)

func seedSessionUser(t *testing.T, s *store.Store, name string) int64 {
	t.Helper()
	id, err := s.CreateUser(store.User{Username: name, PasswordHash: "h", Role: "viewer", CreatedAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestSessionsListRotateDelete(t *testing.T) {
	s := openTestStore(t)
	alice := seedSessionUser(t, s, "alice")
	bob := seedSessionUser(t, s, "bob")
	t0 := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	save := func(user int64, hash, sid, name string, created time.Time, exp time.Time) {
		t.Helper()
		if err := s.SaveRefreshToken(store.RefreshToken{
			UserID: user, TokenHash: hash, ExpiresAt: exp, SessionID: sid, DeviceName: name,
			UserAgent: "ua-" + sid, IP: "10.0.0.1", CreatedAt: created, LastUsedAt: created,
		}); err != nil {
			t.Fatal(err)
		}
	}
	save(alice, "h1", "s1", "TV", t0, t0.Add(30*24*time.Hour))
	save(alice, "h2", "s2", "Phone", t0.Add(time.Hour), t0.Add(30*24*time.Hour))
	save(alice, "h3", "s3", "Old", t0, t0.Add(time.Minute)) // expired below
	save(bob, "h4", "s4", "Bob", t0, t0.Add(30*24*time.Hour))

	now := t0.Add(2 * time.Hour)
	list, err := s.ListSessions(alice, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != "s2" || list[1].ID != "s1" {
		t.Fatalf("list = %+v, want s2 then s1 (expired and Bob's left out)", list)
	}

	// Rotating s1 keeps the session but moves it to the top.
	next, _ := s.RefreshTokenByHash("h1")
	next.TokenHash, next.LastUsedAt, next.IP = "h1b", now, "10.0.0.9"
	if err := s.RotateRefreshToken("h1", next); err != nil {
		t.Fatal(err)
	}
	if err := s.RotateRefreshToken("h1", next); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("second rotate of h1: %v, want ErrNoRows", err)
	}
	list, _ = s.ListSessions(alice, now)
	if len(list) != 2 || list[0].ID != "s1" || list[0].IP != "10.0.0.9" || list[0].DeviceName != "TV" || !list[0].CreatedAt.Equal(t0) {
		t.Fatalf("after rotate = %+v", list)
	}

	if ok, _ := s.SessionExists(alice, "s1"); !ok {
		t.Fatal("s1 should exist")
	}
	if ok, _ := s.SessionExists(bob, "s1"); ok {
		t.Fatal("s1 is not Bob's")
	}
	if ok, err := s.DeleteSession(bob, "s1"); err != nil || ok {
		t.Fatalf("Bob deleting s1: %v %v", ok, err)
	}
	if ok, err := s.DeleteSession(alice, "s1"); err != nil || !ok {
		t.Fatalf("delete s1: %v %v", ok, err)
	}
	if ok, _ := s.SessionExists(alice, "s1"); ok {
		t.Fatal("s1 still exists")
	}

	// Revoke others keeps s2, bumps the version, leaves Bob alone.
	before, _ := s.UserByID(alice)
	if err := s.RevokeOtherSessions(alice, "s2"); err != nil {
		t.Fatal(err)
	}
	after, _ := s.UserByID(alice)
	if after.TokenVersion != before.TokenVersion+1 {
		t.Fatalf("token version %d → %d", before.TokenVersion, after.TokenVersion)
	}
	if _, err := s.RefreshTokenByHash("h3"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("h3 survived: %v", err)
	}
	if _, err := s.RefreshTokenByHash("h2"); err != nil {
		t.Fatalf("kept session gone: %v", err)
	}
	if ok, _ := s.SessionExists(bob, "s4"); !ok {
		t.Fatal("Bob's session was revoked")
	}
	if err := s.RevokeOtherSessions(9999, "x"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unknown user: %v", err)
	}
}

// Refresh tokens from before migration 0012 each get their own session id.
func TestSessionMigrationBackfillsIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	uid := seedSessionUser(t, s, "alice")
	_ = s.Close()

	// Roll the database back to before 0012 and add two old-style tokens.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`DROP INDEX refresh_tokens_session`,
		`DROP INDEX refresh_tokens_user`,
		`ALTER TABLE refresh_tokens DROP COLUMN session_id`,
		`ALTER TABLE refresh_tokens DROP COLUMN device_name`,
		`ALTER TABLE refresh_tokens DROP COLUMN user_agent`,
		`ALTER TABLE refresh_tokens DROP COLUMN ip`,
		`ALTER TABLE refresh_tokens DROP COLUMN created_at`,
		`ALTER TABLE refresh_tokens DROP COLUMN last_used_at`,
		`DELETE FROM schema_migrations WHERE filename = '0012_sessions.sql'`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exp := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	for _, h := range []string{"a", "b"} {
		if _, err := db.Exec(`INSERT INTO refresh_tokens (user_id, token_hash, expires_at) VALUES (?, ?, ?)`, uid, h, exp); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()

	s, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	list, err := s.ListSessions(uid, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID == "" || list[1].ID == "" || list[0].ID == list[1].ID {
		t.Fatalf("migrated sessions = %+v", list)
	}
	if !list[0].CreatedAt.IsZero() || !list[0].LastUsedAt.IsZero() {
		t.Fatalf("unknown times should be zero: %+v", list[0])
	}
}
