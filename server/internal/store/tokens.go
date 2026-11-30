package store

import (
	"database/sql"
	"time"
)

// RefreshToken is a stored (hashed) refresh token. Every token belongs to a
// session (one signed-in device); rotation replaces the token but keeps the
// session's id, name and start time.
type RefreshToken struct {
	ID        int64
	UserID    int64
	TokenHash string
	ExpiresAt time.Time

	SessionID  string
	DeviceName string
	UserAgent  string
	IP         string
	CreatedAt  time.Time // when the session signed in
	LastUsedAt time.Time // last sign-in or refresh
}

// Session is one signed-in device of a user.
type Session struct {
	ID         string
	DeviceName string
	UserAgent  string
	IP         string
	CreatedAt  time.Time // zero for sessions from before sessions were tracked
	LastUsedAt time.Time // zero likewise
	ExpiresAt  time.Time
}

const refreshTokenCols = `id, user_id, token_hash, expires_at, session_id, device_name, user_agent, ip, created_at, last_used_at`

// SaveRefreshToken inserts a refresh token row.
func (s *Store) SaveRefreshToken(t RefreshToken) error {
	return insertRefreshToken(s.db, t)
}

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func insertRefreshToken(db execer, t RefreshToken) error {
	_, err := db.Exec(`
		INSERT INTO refresh_tokens (user_id, token_hash, expires_at, session_id, device_name, user_agent, ip, created_at, last_used_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, t.UserID, t.TokenHash, formatTime(t.ExpiresAt), t.SessionID, t.DeviceName, t.UserAgent, t.IP,
		formatOptionalTime(t.CreatedAt), formatOptionalTime(t.LastUsedAt))
	return err
}

func formatOptionalTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return formatTime(t)
}

// RefreshTokenByHash returns the token with the given hash, or sql.ErrNoRows.
func (s *Store) RefreshTokenByHash(hash string) (RefreshToken, error) {
	var t RefreshToken
	var exp, created, used string
	err := s.db.QueryRow(`SELECT `+refreshTokenCols+` FROM refresh_tokens WHERE token_hash = ?`, hash).
		Scan(&t.ID, &t.UserID, &t.TokenHash, &exp, &t.SessionID, &t.DeviceName, &t.UserAgent, &t.IP, &created, &used)
	if err != nil {
		return RefreshToken{}, err
	}
	if t.ExpiresAt, err = parseTime(exp); err != nil {
		return RefreshToken{}, err
	}
	if t.CreatedAt, err = parseTime(created); err != nil {
		return RefreshToken{}, err
	}
	if t.LastUsedAt, err = parseTime(used); err != nil {
		return RefreshToken{}, err
	}
	return t, nil
}

// RotateRefreshToken replaces the token oldHash with next in one
// transaction, so the session never has a moment with no live token.
// Returns sql.ErrNoRows if oldHash is gone (already used or revoked).
func (s *Store) RotateRefreshToken(oldHash string, next RefreshToken) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`DELETE FROM refresh_tokens WHERE token_hash = ?`, oldHash)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return sql.ErrNoRows
	}
	if err := insertRefreshToken(tx, next); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteRefreshToken removes a token by hash.
func (s *Store) DeleteRefreshToken(hash string) error {
	_, err := s.db.Exec(`DELETE FROM refresh_tokens WHERE token_hash = ?`, hash)
	return err
}

// DeleteExpiredRefreshTokens removes tokens with ExpiresAt before now.
func (s *Store) DeleteExpiredRefreshTokens(now time.Time) error {
	_, err := s.db.Exec(`DELETE FROM refresh_tokens WHERE expires_at < ?`, formatTime(now))
	return err
}

// ListSessions returns the user's unexpired sessions, most recently used
// first.
func (s *Store) ListSessions(userID int64, now time.Time) ([]Session, error) {
	// A session normally has one row; during the brief rotation overlap the
	// newest row (MAX(expires_at)) supplies the bare columns.
	rows, err := s.db.Query(`
		SELECT session_id, device_name, user_agent, ip, MIN(created_at), last_used_at, MAX(expires_at)
		FROM refresh_tokens
		WHERE user_id = ? AND expires_at > ?
		GROUP BY session_id
		ORDER BY last_used_at DESC, MIN(created_at) DESC
	`, userID, formatTime(now))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Session
	for rows.Next() {
		var x Session
		var created, used, exp string
		if err := rows.Scan(&x.ID, &x.DeviceName, &x.UserAgent, &x.IP, &created, &used, &exp); err != nil {
			return nil, err
		}
		if x.CreatedAt, err = parseTime(created); err != nil {
			return nil, err
		}
		if x.LastUsedAt, err = parseTime(used); err != nil {
			return nil, err
		}
		if x.ExpiresAt, err = parseTime(exp); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// SessionExists reports whether the user still has a token in session id.
// Expiry is not checked: an access token outlives its refresh token by at
// most its own 15 minutes.
func (s *Store) SessionExists(userID int64, sessionID string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(1) FROM refresh_tokens WHERE user_id = ? AND session_id = ?`,
		userID, sessionID).Scan(&n)
	return n > 0, err
}

// DeleteSession signs out one session of the user. It reports false if the
// user has no such session.
func (s *Store) DeleteSession(userID int64, sessionID string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM refresh_tokens WHERE user_id = ? AND session_id = ?`, userID, sessionID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RevokeOtherSessions ends every session of the user except keepSessionID:
// it bumps token_version (so all access tokens, the caller's included, stop
// working; the caller needs a new one) and deletes the other sessions'
// refresh tokens. Returns sql.ErrNoRows if the user does not exist.
func (s *Store) RevokeOtherSessions(userID int64, keepSessionID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`UPDATE users SET token_version = token_version + 1 WHERE id = ?`, userID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return sql.ErrNoRows
	}
	if _, err := tx.Exec(`DELETE FROM refresh_tokens WHERE user_id = ? AND session_id != ?`, userID, keepSessionID); err != nil {
		return err
	}
	return tx.Commit()
}
