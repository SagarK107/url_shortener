package main

import (
	"fmt"
	"sync"
	"testing"
)

// TestMemoryStore runs the shared Store tests against MemoryStore.
// When SQLStore exists, add a TestSQLStore that calls runStoreTests the
// same way, with a factory that opens a fresh database.
func TestMemoryStore(t *testing.T) {
	runStoreTests(t, func(t *testing.T) Store {
		return NewMemoryStore()
	})
}

// runStoreTests checks the behaviour every Store must have, using only the
// Store interface. newStore must return a fresh, empty store each time it
// is called, so subtests never see each other's data.
func runStoreTests(t *testing.T, newStore func(t *testing.T) Store) {
	t.Run("new URL gets a new code", func(t *testing.T) {
		store := newStore(t)

		code, existed, err := store.GetOrCreate(t.Context(), "https://go.dev")
		if err != nil {
			t.Fatalf("GetOrCreate: unexpected error: %v", err)
		}
		if code == "" {
			t.Error("got an empty code")
		}
		if existed {
			t.Error("existed = true for a URL never seen before, want false")
		}
	})

	t.Run("same URL twice gives the same code", func(t *testing.T) {
		store := newStore(t)

		first, _, err := store.GetOrCreate(t.Context(), "https://go.dev")
		if err != nil {
			t.Fatalf("first GetOrCreate: %v", err)
		}
		second, existed, err := store.GetOrCreate(t.Context(), "https://go.dev")
		if err != nil {
			t.Fatalf("second GetOrCreate: %v", err)
		}
		if second != first {
			t.Errorf("second code = %q, want the first code %q", second, first)
		}
		if !existed {
			t.Error("existed = false on the second call, want true")
		}
	})

	t.Run("different URLs give different codes", func(t *testing.T) {
		store := newStore(t)

		a, _, errA := store.GetOrCreate(t.Context(), "https://go.dev")
		b, _, errB := store.GetOrCreate(t.Context(), "https://example.com")
		if errA != nil || errB != nil {
			t.Fatalf("GetOrCreate errors: %v, %v", errA, errB)
		}
		if a == b {
			t.Errorf("both URLs got code %q", a)
		}
	})

	t.Run("lookup finds each URL by its own code", func(t *testing.T) {
		store := newStore(t)
		urls := []string{"https://go.dev", "https://example.com", "https://htmx.org"}

		// Create all first, then look up all, so a store that mixes
		// up entries (e.g. always returns the newest URL) is caught.
		codes := make([]string, len(urls))
		for i, url := range urls {
			code, _, err := store.GetOrCreate(t.Context(), url)
			if err != nil {
				t.Fatalf("GetOrCreate(%q): %v", url, err)
			}
			codes[i] = code
		}
		for i, url := range urls {
			got, found, err := store.Lookup(t.Context(), codes[i])
			if err != nil || !found || got != url {
				t.Errorf("Lookup(%q) = %q, %v, %v; want %q, true, nil", codes[i], got, found, err, url)
			}
		}
	})

	t.Run("lookup of unknown code is not found, not an error", func(t *testing.T) {
		store := newStore(t)
		// One saved URL, so "not found" can't be explained by an empty store.
		if _, _, err := store.GetOrCreate(t.Context(), "https://go.dev"); err != nil {
			t.Fatalf("GetOrCreate: %v", err)
		}

		for _, code := range []string{"zzzzzzz", ""} {
			got, found, err := store.Lookup(t.Context(), code)
			if err != nil {
				t.Errorf("Lookup(%q): got error %v, want nil (unknown is not a failure)", code, err)
			}
			if found || got != "" {
				t.Errorf("Lookup(%q) = %q, %v; want \"\", false", code, got, found)
			}
		}
	})

	t.Run("concurrent calls for the same URL create one code", func(t *testing.T) {
		quietLogs(t) // GetOrCreate logs every "already exists" hit
		store := newStore(t)

		const n = 50
		codes := make([]string, n)
		existed := make([]bool, n)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				<-start // wait so all goroutines call at the same moment
				code, ex, err := store.GetOrCreate(t.Context(), "https://go.dev/same")
				if err != nil {
					t.Errorf("goroutine %d: %v", i, err)
				}
				codes[i], existed[i] = code, ex
			})
		}
		close(start)
		wg.Wait()

		created := 0
		for i := range n {
			if codes[i] != codes[0] {
				t.Fatalf("got different codes %q and %q for the same URL", codes[0], codes[i])
			}
			if !existed[i] {
				created++
			}
		}
		if created != 1 {
			t.Errorf("%d calls reported creating the code, want exactly 1", created)
		}
	})

	t.Run("concurrent calls for different URLs all get working codes", func(t *testing.T) {
		store := newStore(t)

		const n = 50
		urls := make([]string, n)
		codes := make([]string, n)
		for i := range n {
			urls[i] = fmt.Sprintf("https://example.com/page/%d", i)
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				<-start
				code, _, err := store.GetOrCreate(t.Context(), urls[i])
				if err != nil {
					t.Errorf("GetOrCreate(%q): %v", urls[i], err)
				}
				codes[i] = code
			})
		}
		close(start)
		wg.Wait()

		seen := make(map[string]string) // code -> URL that got it
		for i := range n {
			if other, dup := seen[codes[i]]; dup {
				t.Errorf("code %q given to both %q and %q", codes[i], other, urls[i])
			}
			seen[codes[i]] = urls[i]

			got, found, err := store.Lookup(t.Context(), codes[i])
			if err != nil || !found || got != urls[i] {
				t.Errorf("Lookup(%q) = %q, %v, %v; want %q, true, nil", codes[i], got, found, err, urls[i])
			}
		}
	})
}
