package storage

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	_ "modernc.org/sqlite"
)

// DB wraps the pure-Go SQLite database and AES-256-GCM secret cipher.
type DB struct {
	sql    *sql.DB
	cipher *Cipher
	mu     sync.RWMutex
	path   string
}

// Open initializes SQLite with WAL, foreign keys, busy timeout, and runs schema migrations.
func Open(dbPath, keyPath string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}
	cipher, err := LoadOrCreateCipher(keyPath)
	if err != nil {
		return nil, err
	}
	sqldb, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	sqldb.SetMaxOpenConns(1)
	sqldb.SetMaxIdleConns(1)
	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA foreign_keys=ON;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA synchronous=NORMAL;",
	}
	for _, p := range pragmas {
		if _, err := sqldb.Exec(p); err != nil {
			_ = sqldb.Close()
			return nil, fmt.Errorf("sqlite pragma %s: %w", p, err)
		}
	}
	_ = os.Chmod(dbPath, 0o600)
	d := &DB{sql: sqldb, cipher: cipher, path: dbPath}
	if err := d.migrate(); err != nil {
		_ = sqldb.Close()
		return nil, fmt.Errorf("sqlite migrate: %w", err)
	}
	return d, nil
}

// Close shuts down the underlying SQLite connection.
func (d *DB) Close() error {
	return d.sql.Close()
}

// Cipher returns the secret cipher.
func (d *DB) Cipher() *Cipher {
	return d.cipher
}

// Path returns the database file path.
func (d *DB) Path() string {
	return d.path
}
