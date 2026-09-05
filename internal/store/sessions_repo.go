package store

import (
	"database/sql"
	"fmt"
)

// Session is a persisted portal login. The token itself is never stored, only
// its SHA-256, so a leaked database cannot be replayed against the portal.
type Session struct {
	TokenHash string
	UserID    string
	IP        string
	UserAgent string
	CreatedAt int64
	ExpiresAt int64
}

// SessionsRepo reads and writes persisted sessions.
type SessionsRepo struct{ db *DB }

// Sessions returns the repository handle.
func (d *DB) Sessions() *SessionsRepo { return &SessionsRepo{db: d} }

// CreateSession persists a login.
func (r *SessionsRepo) CreateSession(s Session) error {
	if s.TokenHash == "" || s.UserID == "" {
		return fmt.Errorf("session needs token_hash and user_id")
	}
	if s.ExpiresAt <= 0 {
		return fmt.Errorf("session needs expires_at")
	}
	_, errExec := r.db.sql.Exec(`
		INSERT INTO sessions (token_hash, user_id, ip, user_agent, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (token_hash) DO UPDATE SET
			user_id = excluded.user_id, ip = excluded.ip,
			user_agent = excluded.user_agent, created_at = excluded.created_at,
			expires_at = excluded.expires_at`,
		s.TokenHash, s.UserID, nullIfEmpty(s.IP), nullIfEmpty(s.UserAgent),
		s.CreatedAt, s.ExpiresAt)
	if errExec != nil {
		return fmt.Errorf("insert session: %w", errExec)
	}
	return nil
}

// ByToken loads an unexpired session by token hash; nil when absent or stale.
func (r *SessionsRepo) ByToken(tokenHash string) (*Session, error) {
	var s Session
	errQuery := r.db.sql.QueryRow(`
		SELECT token_hash, user_id, COALESCE(ip,''), COALESCE(user_agent,''),
		       created_at, expires_at
		FROM sessions WHERE token_hash = ? AND expires_at > ?`,
		tokenHash, Now()).Scan(&s.TokenHash, &s.UserID, &s.IP, &s.UserAgent,
		&s.CreatedAt, &s.ExpiresAt)
	if errQuery != nil {
		if errQuery == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("load session: %w", errQuery)
	}
	return &s, nil
}

// ListByUser returns a user's live sessions, newest first.
func (r *SessionsRepo) ListByUser(userID string) ([]Session, error) {
	rows, errQuery := r.db.sql.Query(`
		SELECT token_hash, user_id, COALESCE(ip,''), COALESCE(user_agent,''),
		       created_at, expires_at
		FROM sessions WHERE user_id = ? AND expires_at > ? ORDER BY created_at DESC`,
		userID, Now())
	if errQuery != nil {
		return nil, fmt.Errorf("list sessions: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]Session, 0, 4)
	for rows.Next() {
		var s Session
		if errScan := rows.Scan(&s.TokenHash, &s.UserID, &s.IP, &s.UserAgent,
			&s.CreatedAt, &s.ExpiresAt); errScan != nil {
			return nil, fmt.Errorf("scan session: %w", errScan)
		}
		out = append(out, s)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate sessions: %w", errRows)
	}
	return out, nil
}

// Delete removes one session (logout).
func (r *SessionsRepo) Delete(tokenHash string) error {
	_, errExec := r.db.sql.Exec(`DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	if errExec != nil {
		return fmt.Errorf("delete session: %w", errExec)
	}
	return nil
}

// DeleteOthers removes every session of a user except keepTokenHash.
func (r *SessionsRepo) DeleteOthers(userID, keepTokenHash string) (removed int64, err error) {
	result, errExec := r.db.sql.Exec(
		`DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?`,
		userID, keepTokenHash)
	if errExec != nil {
		return 0, fmt.Errorf("delete other sessions: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	return affected, errRows
}

// DeleteByUser removes every session of a user (password reset, ban).
func (r *SessionsRepo) DeleteByUser(userID string) (removed int64, err error) {
	result, errExec := r.db.sql.Exec(`DELETE FROM sessions WHERE user_id = ?`, userID)
	if errExec != nil {
		return 0, fmt.Errorf("delete user sessions: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	return affected, errRows
}

// DeleteExpired prunes dead sessions; the janitor calls this periodically.
func (r *SessionsRepo) DeleteExpired() (removed int64, err error) {
	result, errExec := r.db.sql.Exec(`DELETE FROM sessions WHERE expires_at <= ?`, Now())
	if errExec != nil {
		return 0, fmt.Errorf("prune sessions: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	return affected, errRows
}
