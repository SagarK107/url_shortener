package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	// A named import (no longer blank) because isUniqueViolation uses the
	// driver's Error type. Importing it still registers the "sqlite" driver.
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib" // SQLite's numeric result codes
)

type SQLStore struct {
	db           *sql.DB
	generateCode func(int) (string, error)
}

// Compile-time check: the build fails here if *SQLStore stops satisfying Store.
var _ Store = (*SQLStore)(nil)

const createTableSQL = `CREATE TABLE IF NOT EXISTS urls(
	
	code TEXT UNIQUE NOT NULL,
	url TEXT UNIQUE NOT NULL

) `

func (s *SQLStore) GetOrCreate(ctx context.Context, url string) (code string, existed bool, err error) {
	row := s.db.QueryRowContext(ctx, "SELECT code from urls where url = ?", url)
	err = row.Scan(&code)

	if err == nil {
		return code, true, nil
	}

	if !errors.Is(err, sql.ErrNoRows) {
		return "", false, fmt.Errorf("looking up url %q: %w", url, err)
	}

	for range maxCodeAttempts {
		code, err := s.generateCode(codeLength)
		if err != nil {
			return "", false, fmt.Errorf("error generating code: %w", err)
		}

		res, err := s.db.ExecContext(ctx, "INSERT INTO urls (code,url) VALUES (?,?) ON CONFLICT(url) DO NOTHING", code, url)

		if isUniqueViolation(err) {
			continue
		}

		if err != nil {
			return "", false, fmt.Errorf("db error: %w", err)
		}
		n, err := res.RowsAffected()

		if err != nil {
			return "", false, fmt.Errorf("checking insert of %q: %w", url, err)
		}

		if n == 0 {
			row = s.db.QueryRowContext(ctx, "SELECT code from urls where url = ?", url)
			err = row.Scan(&code)
			if err != nil {
				return "", false, fmt.Errorf("db error:%w", err)
			}
			return code, true, nil
		}

		return code, false, nil

	}
	return "", false, ErrNoFreeCode

}

func (s *SQLStore) Lookup(ctx context.Context, code string) (string, bool, error) {
	row := s.db.QueryRowContext(ctx, "SELECT url FROM urls WHERE code = ?", code)
	var url string
	err := row.Scan(&url)

	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("looking up code %q: %w", code, err)

	}

	return url, true, nil

}

// isUniqueViolation reports whether err is SQLite refusing a write because a
// UNIQUE column already holds that value. It checks SQLite's numeric error
// code rather than the message text, so a wording change can't break it.
//
// It does not say WHICH column. Use it with an INSERT whose
// "ON CONFLICT(url) DO NOTHING" clause turns a duplicate url into
// "0 rows affected" instead of an error; then the only UNIQUE violation
// left is a duplicate code, i.e. a collision worth retrying.
func isUniqueViolation(err error) bool {
	// errors.As searches err and everything it wraps for a *sqlite.Error,
	// and if it finds one, stores it in sqliteErr.
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}

func (s *SQLStore) Close() error {
	err := s.db.Close()
	if err != nil {
		return err
	}
	return nil
}

func NewSQLStore(ctx context.Context, path string) (*SQLStore, error) {
	sqliteOptions := "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	connectionString := "file:" + path + sqliteOptions
	db, err := sql.Open("sqlite", connectionString)

	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDBCouldNotBeOpened, err)
	}

	err = db.PingContext(ctx)

	if err != nil {
		db.Close()
		return nil, fmt.Errorf("%w: %w", ErrDBCouldNotBeOpened, err)
	}

	_, err = db.ExecContext(ctx, createTableSQL)

	if err != nil {
		db.Close()
		return nil, fmt.Errorf("%w: %w", ErrDBCouldNotBeOpened, err)
	}

	return &SQLStore{
		db:           db,
		generateCode: generateShortURL,
	}, nil

}
