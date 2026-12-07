package main

import (
	"context"
	"errors"
	"fmt"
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

// insertRow saves a link directly with SQL, bypassing GetOrCreate, so tests
// can set up exact data.
func insertRow(t *testing.T, store *SQLStore, code, url string) {
	t.Helper()
	_, err := store.db.ExecContext(t.Context(), "INSERT INTO urls (code, url) VALUES (?, ?)", code, url)
	if err != nil {
		t.Fatalf("inserting (%q, %q): %v", code, url, err)
	}
}

// --- isUniqueViolation -------------------------------------------------

func TestIsUniqueViolation(t *testing.T) {
	store, _ := newTestSQLStore(t)
	insertRow(t, store, "abc1234", "https://go.dev")

	// exec runs one INSERT and returns its error, so each row below gets a
	// real error straight from SQLite.
	exec := func(code, url any) error {
		_, err := store.db.ExecContext(t.Context(), "INSERT INTO urls (code, url) VALUES (?, ?)", code, url)
		return err
	}

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"duplicate code", exec("abc1234", "https://example.com"), true},
		{"duplicate url", exec("xyz9876", "https://go.dev"), true},
		{"wrapped duplicate", fmt.Errorf("saving link: %w", exec("abc1234", "https://htmx.org")), true},
		{"NOT NULL is a different constraint", exec(nil, "https://htmx.org"), false},
		{"unrelated error", errors.New("disk on fire"), false},
		{"no error", nil, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isUniqueViolation(test.err); got != test.want {
				t.Errorf("isUniqueViolation(%v) = %v, want %v", test.err, got, test.want)
			}
		})
	}
}

// --- Lookup --------------------------------------------------------------

func TestSQLStoreLookup(t *testing.T) {
	store, _ := newTestSQLStore(t)
	insertRow(t, store, "abc1234", "https://go.dev")
	insertRow(t, store, "def5678", "https://example.com")
	insertRow(t, store, "ghi9012", "https://htmx.org")

	tests := []struct {
		name      string
		code      string
		wantURL   string
		wantFound bool
	}{
		{"first row", "abc1234", "https://go.dev", true},
		{"middle row", "def5678", "https://example.com", true},
		{"last row", "ghi9012", "https://htmx.org", true},
		{"unknown code", "zzzzzzz", "", false},
		{"empty code", "", "", false},
		// With string-built SQL this would match every row.
		{"injection-shaped code", "x' OR '1'='1", "", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, found, err := store.Lookup(t.Context(), test.code)
			// Unknown codes must NOT be errors: redirect turns errors into 500s.
			if err != nil {
				t.Fatalf("Lookup(%q): unexpected error %v", test.code, err)
			}
			if got != test.wantURL || found != test.wantFound {
				t.Errorf("Lookup(%q) = %q, %v; want %q, %v", test.code, got, found, test.wantURL, test.wantFound)
			}
		})
	}
}

func TestSQLStoreLookupOnClosedDatabase(t *testing.T) {
	store, _ := newTestSQLStore(t)
	insertRow(t, store, "abc1234", "https://go.dev")
	store.Close() // the helper's cleanup closes it again; that's harmless

	got, found, err := store.Lookup(t.Context(), "abc1234")
	if err == nil {
		t.Fatal("Lookup on a closed database: got no error")
	}
	if found || got != "" {
		t.Errorf("Lookup on a closed database = %q, %v; want \"\", false", got, found)
	}
}

// --- GetOrCreate -----------------------------------------------------------

// TestSQLStore runs the shared Store behaviour tests (store_suite_test.go)
// against SQLite, including the 50-goroutine ones.
func TestSQLStore(t *testing.T) {
	runStoreTests(t, func(t *testing.T) Store {
		store, _ := newTestSQLStore(t)
		return store
	})
}

// fakeCodes returns a generator that hands out codes in order, repeating the
// last one forever, and a pointer to how many times it was called.
func fakeCodes(codes ...string) (func(int) (string, error), *int) {
	calls := 0
	return func(int) (string, error) {
		i := min(calls, len(codes)-1)
		calls++
		return codes[i], nil
	}, &calls
}

func TestSQLStoreGetOrCreateRetriesOnCollision(t *testing.T) {
	store, _ := newTestSQLStore(t)
	insertRow(t, store, "aaaaaaa", "https://go.dev")
	gen, calls := fakeCodes("aaaaaaa", "aaaaaaa", "aaaaaaa", "bbbbbbb")
	store.generateCode = gen

	code, existed, err := store.GetOrCreate(t.Context(), "https://example.com")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != "bbbbbbb" || existed {
		t.Errorf("got %q, existed=%v; want %q, existed=false", code, existed, "bbbbbbb")
	}
	if *calls != 4 {
		t.Errorf("generator called %d times, want 4 (3 collisions + 1 success)", *calls)
	}
}

func TestSQLStoreGetOrCreateGivesUp(t *testing.T) {
	store, _ := newTestSQLStore(t)
	insertRow(t, store, "aaaaaaa", "https://go.dev")
	gen, calls := fakeCodes("aaaaaaa") // always taken
	store.generateCode = gen

	_, _, err := store.GetOrCreate(t.Context(), "https://example.com")
	if !errors.Is(err, ErrNoFreeCode) {
		t.Fatalf("got error %v, want ErrNoFreeCode", err)
	}
	if *calls != maxCodeAttempts {
		t.Errorf("generator called %d times, want %d", *calls, maxCodeAttempts)
	}
	// The failure must not have changed anything.
	if n := countRows(t, store); n != 1 {
		t.Errorf("%d rows after giving up, want 1", n)
	}
	if got, _, _ := store.Lookup(t.Context(), "aaaaaaa"); got != "https://go.dev" {
		t.Errorf("existing code now points to %q, want https://go.dev", got)
	}
}

func TestSQLStoreGetOrCreateSucceedsOnLastAttempt(t *testing.T) {
	store, _ := newTestSQLStore(t)
	insertRow(t, store, "aaaaaaa", "https://go.dev")
	codes := make([]string, maxCodeAttempts)
	for i := range codes {
		codes[i] = "aaaaaaa"
	}
	codes[maxCodeAttempts-1] = "bbbbbbb" // only the very last attempt is free
	gen, _ := fakeCodes(codes...)
	store.generateCode = gen

	code, _, err := store.GetOrCreate(t.Context(), "https://example.com")
	if err != nil || code != "bbbbbbb" {
		t.Errorf("got %q, %v; want %q, nil (an off-by-one would give up too early)", code, err, "bbbbbbb")
	}
}

func TestSQLStoreGetOrCreateGeneratorFailure(t *testing.T) {
	store, _ := newTestSQLStore(t)
	store.generateCode = func(int) (string, error) { return "", errors.New("no randomness") }

	if _, _, err := store.GetOrCreate(t.Context(), "https://go.dev"); err == nil {
		t.Fatal("got no error, want the generator's failure")
	}
	if n := countRows(t, store); n != 0 {
		t.Errorf("%d rows after generator failure, want 0", n)
	}
}

func TestSQLStoreGetOrCreateExistingURLSkipsGenerator(t *testing.T) {
	store, _ := newTestSQLStore(t)
	insertRow(t, store, "abc1234", "https://go.dev")
	gen, calls := fakeCodes("zzzzzzz")
	store.generateCode = gen

	code, existed, err := store.GetOrCreate(t.Context(), "https://go.dev")
	if err != nil || code != "abc1234" || !existed {
		t.Errorf("got %q, existed=%v, %v; want %q, existed=true, nil", code, existed, err, "abc1234")
	}
	if *calls != 0 {
		t.Errorf("generator called %d times for an existing URL, want 0", *calls)
	}
}

// Simulates the race: another request saves the same URL AFTER our "do I
// already have it?" check but BEFORE our INSERT. The fake generator runs in
// exactly that gap, so it plays the other request. GetOrCreate must return
// the other request's code, not fail and not create a second code.
func TestSQLStoreGetOrCreateLosesRaceForSameURL(t *testing.T) {
	store, _ := newTestSQLStore(t)
	store.generateCode = func(int) (string, error) {
		insertRow(t, store, "winner1", "https://go.dev") // the "other request"
		return "loser22", nil
	}

	code, existed, err := store.GetOrCreate(t.Context(), "https://go.dev")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != "winner1" || !existed {
		t.Errorf("got %q, existed=%v; want the winner's %q, existed=true", code, existed, "winner1")
	}
	if n := countRows(t, store); n != 1 {
		t.Errorf("%d rows, want 1 (one code per URL)", n)
	}
}

// The INSERT can fail for reasons other than a duplicate (disk full, file
// locked too long, database closed). GetOrCreate must return that error,
// not panic and not report success. The fake generator closes the database
// in the gap between the SELECT (which succeeds) and the INSERT (which fails).
func TestSQLStoreGetOrCreateInsertFails(t *testing.T) {
	store, _ := newTestSQLStore(t)
	store.generateCode = func(int) (string, error) {
		store.Close()
		return "abc1234", nil
	}

	code, existed, err := store.GetOrCreate(t.Context(), "https://go.dev")
	if err == nil {
		t.Fatalf("got %q, existed=%v, no error; want the INSERT's error", code, existed)
	}
	if code != "" || existed {
		t.Errorf("got %q, existed=%v alongside the error; want \"\", false", code, existed)
	}
}
