// internal/store/store.go

// Package store keeps what M3owsic learns in one SQLite file.
package store

import (
	"cmp"
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sync"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

//go:embed migrations/*.sql
var migrations embed.FS

// ErrNotFound means the asked row does not exist.
var ErrNotFound = errors.New("not found")

// Store is the open database.
type Store struct {
	db *sql.DB

	turn    sync.Mutex // held by the call that commits
	waiting sync.Mutex // guards calls
	calls   []*call
}

// Open creates the file when needed and brings its tables up to date.
func Open(ctx context.Context, path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create data folder: %w", err)
	}
	// Transactions take the write lock when they begin, so two m3owsic processes
	// wait for each other instead of failing halfway.
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: url.Values{
		"_pragma": {"busy_timeout(5000)", "journal_mode(WAL)", "foreign_keys(1)"},
		"_txlock": {"immediate"},
	}.Encode()}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	// Inside one process the calls queue up in order. SQLite itself lets a writer starve
	// behind many readers.
	db.SetMaxOpenConns(1)
	if err := migrate(ctx, db); err != nil {
		return nil, errors.Join(fmt.Errorf("open database %s: %w", path, err), db.Close())
	}
	return &Store{db: db}, nil
}

func migrate(ctx context.Context, db *sql.DB) error {
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	// NewProvider returns an error when the folder holds no migration.
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, files)
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// Tx is one transaction. It is valid only inside the function given to InTx.
type Tx struct {
	ctx context.Context
	tx  *sql.Tx
}

// call is one InTx that waits for its turn.
type call struct {
	ctx  context.Context //nolint:containedctx // each waiting call keeps its own
	fn   func(*Tx) error
	err  error
	done bool
}

// InTx commits everything fn did, or nothing when fn returns an error. fn must not call
// InTx. Calls that wait at the same time share one commit, because each commit waits for
// the disk.
func (s *Store) InTx(ctx context.Context, fn func(*Tx) error) error {
	own := &call{ctx: ctx, fn: fn}
	s.waiting.Lock()
	s.calls = append(s.calls, own)
	s.waiting.Unlock()

	s.turn.Lock()
	defer s.turn.Unlock()
	if own.done {
		return own.err
	}
	s.waiting.Lock()
	calls := s.calls
	s.calls = nil
	s.waiting.Unlock()
	if err := s.commit(calls); err != nil {
		for _, c := range calls {
			c.err = cmp.Or(c.err, err)
		}
	}
	for _, c := range calls {
		c.done = true
	}
	return own.err
}

// commit runs every call in one transaction. A call that fails leaves the others alone.
func (s *Store) commit(calls []*call) error {
	// SQLite undoes the whole transaction when a statement is cancelled, which would hit
	// the other calls too. So a cancelled call stops before or after fn.
	ctx := context.WithoutCancel(calls[0].ctx)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // does nothing after a commit
	for _, c := range calls {
		if c.err = c.ctx.Err(); c.err != nil {
			continue
		}
		if _, err := tx.ExecContext(ctx, "SAVEPOINT one"); err != nil {
			return fmt.Errorf("begin transaction: %w", err)
		}
		end := "RELEASE one"
		if c.err = cmp.Or(c.fn(&Tx{ctx: context.WithoutCancel(c.ctx), tx: tx}), c.ctx.Err()); c.err != nil {
			end = "ROLLBACK TO one; RELEASE one"
		}
		if _, err := tx.ExecContext(ctx, end); err != nil {
			return fmt.Errorf("end transaction: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func (t *Tx) exec(query string, args ...any) error {
	if _, err := t.tx.ExecContext(t.ctx, query, args...); err != nil {
		return fmt.Errorf("write database: %w", err)
	}
	return nil
}

// collect reads every row of a query through scan.
func collect[T any](t *Tx, scan func(func(...any) error) (T, error), query string, args ...any) ([]T, error) {
	rows, err := t.tx.QueryContext(t.ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("read database: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var all []T
	for rows.Next() {
		one, err := scan(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("read database: %w", err)
		}
		all = append(all, one)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read database: %w", err)
	}
	return all, nil
}

// single is collect for a query that matches at most one row.
func single[T any](t *Tx, scan func(func(...any) error) (T, error), query string, args ...any) (T, error) {
	all, err := collect(t, scan, query, args...)
	if err == nil && len(all) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		var none T
		return none, err
	}
	return all[0], nil
}
