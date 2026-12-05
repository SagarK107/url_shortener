package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// newTestSQLStore opens a SQLStore on a fresh database file in a temporary
// folder that Go deletes when the test ends. Each call gets its own file,
// so tests never share data.
func newTestSQLStore(t *testing.T) (*SQLStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")

	store, err := NewSQLStore(t.Context(), path)
	if err != nil {
		t.Fatalf("NewSQLStore(%q): %v", path, err)
	}
	// Close before the temp folder is deleted: Windows can't delete a file
	// that is still open. Cleanups run in reverse order, so this runs first.
	t.Cleanup(func() { store.Close() })

	return store, path
}

// countRows returns how many rows the urls table holds.
func countRows(t *testing.T, store *SQLStore) int {
	t.Helper()
	var n int
	if err := store.db.QueryRowContext(t.Context(), "SELECT count(*) FROM urls").Scan(&n); err != nil {
		t.Fatalf("counting rows: %v", err)
	}
	return n
}

func TestNewSQLStoreCreatesEmptyTable(t *testing.T) {
	store, _ := newTestSQLStore(t)

	// The query fails with "no such table" if the table wasn't created.
	if n := countRows(t, store); n != 0 {
		t.Errorf("new database has %d rows, want 0", n)
	}
}

// Simulates a restart: open, save a row, close, open the same file again.
func TestNewSQLStoreReopensExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")

	first, err := NewSQLStore(t.Context(), path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	_, err = first.db.ExecContext(t.Context(),
		"INSERT INTO urls (code, url) VALUES (?, ?)", "abc1234", "https://go.dev")
	if err != nil {
		first.Close()
		t.Fatalf("inserting row: %v", err)
	}
	first.Close()

	// Second open must not fail on the existing table ...
	second, err := NewSQLStore(t.Context(), path)
	if err != nil {
		t.Fatalf("reopening the same file: %v", err)
	}
	t.Cleanup(func() { second.Close() })

	// ... and the data saved before the "restart" must still be there.
	if n := countRows(t, second); n != 1 {
		t.Errorf("after reopening: %d rows, want 1", n)
	}
}

func TestNewSQLStoreFailsOnBadPath(t *testing.T) {
	// SQLite creates a missing file, but not a missing folder.
	path := filepath.Join(t.TempDir(), "no-such-folder", "test.db")

	store, err := NewSQLStore(t.Context(), path)
	if err == nil {
		store.Close()
		t.Fatalf("NewSQLStore(%q) succeeded, want an error", path)
	}
	if !errors.Is(err, ErrDBCouldNotBeOpened) {
		t.Errorf("error = %v, want it to wrap ErrDBCouldNotBeOpened", err)
	}
}

func TestNewSQLStoreRespectsCancelledContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // already cancelled, like a Ctrl+C during startup

	store, err := NewSQLStore(ctx, path)
	if err == nil {
		store.Close()
		t.Fatal("NewSQLStore with a cancelled context succeeded, want an error")
	}
}

// GetOrCreate (S5) depends on the database refusing duplicates, so check
// the UNIQUE constraints really exist.
func TestSQLStoreSchemaRejectsDuplicates(t *testing.T) {
	const insert = "INSERT INTO urls (code, url) VALUES (?, ?)"

	// Every row is inserted after this one already exists.
	const existingCode, existingURL = "abc1234", "https://go.dev"

	tests := []struct {
		name string
		code any // any, so a row can pass nil (SQL NULL)
		url  any
		why  string
	}{
		{"duplicate code", existingCode, "https://example.com", "one code would point to two URLs"},
		{"duplicate url", "xyz9876", existingURL, "one URL would get two codes"},
		{"null code", nil, "https://htmx.org", "a link with no code"},
		{"null url", "xyz9876", nil, "a code pointing nowhere"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store, _ := newTestSQLStore(t)
			if _, err := store.db.ExecContext(t.Context(), insert, existingCode, existingURL); err != nil {
				t.Fatalf("inserting first row: %v", err)
			}

			if _, err := store.db.ExecContext(t.Context(), insert, test.code, test.url); err == nil {
				t.Errorf("insert (%v, %v) succeeded, want it rejected: %s", test.code, test.url, test.why)
			}
		})
	}
}

// The pragmas in the connection string must actually reach SQLite.
func TestNewSQLStoreAppliesPragmas(t *testing.T) {
	store, _ := newTestSQLStore(t)

	var mode string
	if err := store.db.QueryRowContext(t.Context(), "PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatalf("reading journal_mode: %v", err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, want %q", mode, "wal")
	}

	var timeout int
	if err := store.db.QueryRowContext(t.Context(), "PRAGMA busy_timeout").Scan(&timeout); err != nil {
		t.Fatalf("reading busy_timeout: %v", err)
	}
	if timeout != 5000 {
		t.Errorf("busy_timeout = %d, want 5000", timeout)
	}
}
