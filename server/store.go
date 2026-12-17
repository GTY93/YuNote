package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var (
	errNotFound   = errors.New("not found")
	errSlugExists = errors.New("slug exists")
	errConflict   = errors.New("revision conflict")
)

const schemaVersion = 1

type Note struct {
	ID           int64
	Slug         string
	Body         string
	Revision     int64
	LockMode     string
	PWHash       string
	OwnerHash    string
	RecoveryHash string
	CreatedAt    int64
	UpdatedAt    int64
	ExpiresAt    sql.NullInt64
	DeletedAt    sql.NullInt64
}

type Session struct {
	TokenHash string
	NoteID    int64
	Role      string
	ExpiresAt int64
}

type Store struct {
	db *sql.DB
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func sqliteDSN(path string, readOnly bool) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	if readOnly {
		// Snapshot files are closed and self-contained; immutable avoids any
		// write access when verifying a backup.
		q.Set("mode", "ro")
		q.Set("immutable", "1")
		return "file:" + path + "?" + q.Encode()
	}
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "foreign_keys(1)")
	return "file:" + path + "?" + q.Encode()
}

func OpenStore(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", sqliteDSN(path, false))
	if err != nil {
		return nil, err
	}
	// Single connection keeps every transaction serialised, which removes
	// SQLITE_BUSY races entirely for this single-instance workload.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS notes (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			slug TEXT NOT NULL UNIQUE,
			body TEXT NOT NULL DEFAULT '',
			revision INTEGER NOT NULL DEFAULT 1,
			lock_mode TEXT NOT NULL DEFAULT 'none' CHECK (lock_mode IN ('none','edit','view')),
			pw_hash TEXT NOT NULL DEFAULT '',
			owner_hash TEXT NOT NULL DEFAULT '',
			recovery_hash TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			expires_at INTEGER,
			deleted_at INTEGER
		)`,
		`CREATE TABLE IF NOT EXISTS sessions (
			token_hash TEXT PRIMARY KEY,
			note_id INTEGER NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
			role TEXT NOT NULL CHECK (role IN ('owner','unlock')),
			created_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_note ON sessions(note_id)`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	var ver string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key='schema_version'`).Scan(&ver)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = s.db.Exec(`INSERT INTO meta(key, value) VALUES('schema_version', ?)`, fmt.Sprint(schemaVersion))
		return err
	}
	if err != nil {
		return err
	}
	if ver != fmt.Sprint(schemaVersion) {
		return fmt.Errorf("unsupported schema version %q (want %d)", ver, schemaVersion)
	}
	return nil
}

func (s *Store) withTx(fn func(tx *sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

const noteColumns = `id, slug, body, revision, lock_mode, pw_hash, owner_hash, recovery_hash, created_at, updated_at, expires_at, deleted_at`

func scanNote(row interface{ Scan(...any) error }) (*Note, error) {
	var n Note
	err := row.Scan(&n.ID, &n.Slug, &n.Body, &n.Revision, &n.LockMode, &n.PWHash, &n.OwnerHash,
		&n.RecoveryHash, &n.CreatedAt, &n.UpdatedAt, &n.ExpiresAt, &n.DeletedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

// getActiveNote returns a note that is neither deleted nor expired.
func getActiveNote(ctx context.Context, q queryer, slug string, now int64) (*Note, error) {
	n, err := scanNote(q.QueryRowContext(ctx,
		`SELECT `+noteColumns+` FROM notes WHERE slug = ? AND deleted_at IS NULL
		 AND (expires_at IS NULL OR expires_at > ?)`, slug, now))
	if err != nil || n == nil {
		return nil, err
	}
	return n, nil
}

func getNoteByID(ctx context.Context, q queryer, id int64) (*Note, error) {
	return scanNote(q.QueryRowContext(ctx, `SELECT `+noteColumns+` FROM notes WHERE id = ?`, id))
}

func (s *Store) slugExists(ctx context.Context, slug string) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM notes WHERE slug = ?`, slug).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func insertNoteTx(ctx context.Context, tx *sql.Tx, n *Note) (int64, error) {
	res, err := tx.ExecContext(ctx,
		`INSERT INTO notes(slug, body, revision, lock_mode, pw_hash, owner_hash, recovery_hash, created_at, updated_at, expires_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?)`,
		n.Slug, n.Body, n.Revision, n.LockMode, n.PWHash, n.OwnerHash, n.RecoveryHash, n.CreatedAt, n.UpdatedAt, n.ExpiresAt)
	if err != nil {
		if isUniqueViolation(err) {
			return 0, errSlugExists
		}
		return 0, err
	}
	return res.LastInsertId()
}

func isUniqueViolation(err error) bool {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	return strings.Contains(msg, "UNIQUE constraint failed") || strings.Contains(msg, "constraint failed: UNIQUE")
}

func insertSessionTx(ctx context.Context, tx *sql.Tx, tokenHash string, noteID int64, role string, now, expires int64) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO sessions(token_hash, note_id, role, created_at, expires_at) VALUES(?,?,?,?,?)
		 ON CONFLICT(token_hash) DO UPDATE SET note_id=excluded.note_id, role=excluded.role,
		 created_at=excluded.created_at, expires_at=excluded.expires_at`,
		tokenHash, noteID, role, now, expires)
	return err
}

func getSession(ctx context.Context, q queryer, tokenHash string, now int64) (*Session, error) {
	var sess Session
	err := q.QueryRowContext(ctx,
		`SELECT token_hash, note_id, role, expires_at FROM sessions WHERE token_hash = ? AND expires_at > ?`,
		tokenHash, now).Scan(&sess.TokenHash, &sess.NoteID, &sess.Role, &sess.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sess, nil
}

func deleteSession(ctx context.Context, q queryer, tokenHash string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func deleteUnlockSessionsTx(ctx context.Context, tx *sql.Tx, noteID int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE note_id = ? AND role = 'unlock'`, noteID)
	return err
}

func deleteAllSessionsTx(ctx context.Context, tx *sql.Tx, noteID int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE note_id = ?`, noteID)
	return err
}

func (s *Store) deleteExpiredSessions(ctx context.Context, now int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, now)
	return err
}

func (s *Store) ping(ctx context.Context) error {
	var one int
	return s.db.QueryRowContext(ctx, `SELECT 1`).Scan(&one)
}

// BackupTo writes a consistent snapshot using VACUUM INTO; safe while serving.
func (s *Store) BackupTo(ctx context.Context, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(dest); err == nil {
		return fmt.Errorf("backup destination already exists: %s", dest)
	}
	quoted := "'" + strings.ReplaceAll(dest, "'", "''") + "'"
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO `+quoted); err != nil {
		return err
	}
	_, err := os.Stat(dest)
	return err
}

func nowUnix() int64 { return time.Now().Unix() }

func deleteExpiredSessionsTx(ctx context.Context, tx *sql.Tx, now int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, now)
	return err
}
