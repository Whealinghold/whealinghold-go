package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"strconv"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver
	_ "modernc.org/sqlite"             // registers the "sqlite" database/sql driver (pure Go, no cgo)
)

// SQL is a Store over database/sql. The statements are portable (doc/driver/persistence.md),
// so SQLite and Postgres are the same type opened with another driver.
type SQL struct {
	db    *sql.DB
	order string // ORDER BY expression for List: byte order on both backends
}

// Open picks a backend from a URL: "sqlite:path/to/file.db" or "postgres://user:pass@host/db".
func Open(ctx context.Context, rawurl string) (Store, error) {
	switch {
	case strings.HasPrefix(rawurl, "sqlite:"):
		return OpenSQLite(ctx, strings.TrimPrefix(rawurl, "sqlite:"))
	case strings.HasPrefix(rawurl, "postgres:"), strings.HasPrefix(rawurl, "postgresql:"):
		return OpenPostgres(ctx, rawurl)
	}
	return nil, fmt.Errorf("unknown database URL (want sqlite:PATH or postgres://...)")
}

// OpenSQLite opens (creating if needed) a SQLite file and migrates it.
func OpenSQLite(ctx context.Context, path string) (*SQL, error) {
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "busy_timeout(5000)")
	dsn := "file:" + (&url.URL{Path: path}).EscapedPath() + "?" + q.Encode()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite has one writer; one connection means no "database is locked"
	if err := migrate(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &SQL{db: db, order: "key"}, nil // SQLite compares text bytewise by default
}

// migrationLock is the Postgres advisory lock that keeps two drivers starting at once
// from running the same migration twice.
const migrationLock = 7_262_841_001

// OpenPostgres connects to Postgres (a postgres:// URL) and migrates it. The pool is
// small: the store worker runs one call at a time.
func OpenPostgres(ctx context.Context, rawurl string) (*SQL, error) {
	db, err := sql.Open("pgx", rawurl)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if err := migrateLocked(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &SQL{db: db, order: `key COLLATE "C"`}, nil // "C" is byte order, as in SQLite
}

// migrateLocked runs migrate while holding a session-level advisory lock.
func migrateLocked(ctx context.Context, db *sql.DB) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, migrationLock); err != nil {
		return err
	}
	defer func() {
		// Best effort: closing the connection drops the session lock anyway.
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, migrationLock)
	}()
	return migrate(ctx, db)
}

func (s *SQL) Save(ctx context.Context, key string, data []byte) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO lib_objects (key, data, updated_at) VALUES ($1, $2, $3)
		 ON CONFLICT (key) DO UPDATE SET data = excluded.data, updated_at = excluded.updated_at`,
		key, string(data), time.Now().UTC().Format(time.RFC3339))
	return err
}

func (s *SQL) Load(ctx context.Context, key string) ([]byte, error) {
	var data string
	err := s.db.QueryRowContext(ctx, `SELECT data FROM lib_objects WHERE key = $1`, key).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return []byte(data), err
}

// List uses LIKE with "\" as the escape, so "_" and "%" in a prefix match
// themselves. Keys are lower case, so LIKE's case rules do not matter. The sort is
// the database's own order; for these keys it is the same on both backends.
func (s *SQL) List(ctx context.Context, prefix string) ([]string, error) {
	pattern := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(prefix) + "%"
	// s.order is one of two constants set by the constructors, never input.
	query := `SELECT key FROM lib_objects WHERE key LIKE $1 ESCAPE '\' ORDER BY ` + s.order + ` LIMIT $2` //nolint:gosec // G202: s.order is a constructor constant
	rows, err := s.db.QueryContext(ctx, query, pattern, MaxList+1)                                        //nolint:gosec // G701: query holds only that constant

	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []string{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(keys) > MaxList {
		return nil, ErrTooMany
	}
	return keys, nil
}

func (s *SQL) Close() error { return s.db.Close() }

//go:embed migrations
var migrationFiles embed.FS

// Two migration tracks, each with its own version counter (doc/driver/persistence.md).
// The driver track has no files until the driver needs a table of its own.
var tracks = []string{"driver", "lib"}

// migrate applies, in order, every migration file not yet recorded. Files are
// named NNNN_name.sql and hold statements separated by ";". Each file runs in
// one transaction together with its record, so a failure leaves nothing half done.
func migrate(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS driver_migrations (
		track      TEXT NOT NULL,
		version    INTEGER NOT NULL,
		applied_at TEXT NOT NULL,
		PRIMARY KEY (track, version)
	)`); err != nil {
		return err
	}
	for _, track := range tracks {
		files, err := fs.ReadDir(migrationFiles, "migrations/"+track)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		var done int
		if err := db.QueryRowContext(ctx,
			`SELECT COALESCE(MAX(version), 0) FROM driver_migrations WHERE track = $1`, track).Scan(&done); err != nil {
			return err
		}
		for _, f := range files { // ReadDir sorts by name
			num, _, _ := strings.Cut(f.Name(), "_")
			v, err := strconv.Atoi(num)
			if err != nil {
				return fmt.Errorf("migration %s/%s: name must start with a number", track, f.Name())
			}
			if v <= done {
				continue
			}
			src, err := migrationFiles.ReadFile("migrations/" + track + "/" + f.Name())
			if err != nil {
				return err
			}
			if err := apply(ctx, db, track, v, string(src)); err != nil {
				return fmt.Errorf("migration %s/%s: %w", track, f.Name(), err)
			}
		}
	}
	return nil
}

func apply(ctx context.Context, db *sql.DB, track string, version int, src string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // a no-op after Commit; after an error the first error wins
	for _, stmt := range strings.Split(src, ";") {
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO driver_migrations (track, version, applied_at) VALUES ($1, $2, $3)`,
		track, version, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	return tx.Commit()
}
