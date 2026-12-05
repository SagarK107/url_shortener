package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	_ "modernc.org/sqlite"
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
	return "", false, errors.New("not implemented")
}

func (s *SQLStore) Lookup(ctx context.Context, code string) (string, bool, error) {
	return "", false, errors.New("not implemented")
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
