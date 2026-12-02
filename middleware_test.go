package main

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// quietLogs discards slog output for the rest of the test, so deliberate
// panics don't fill the test output with stack traces.
func quietLogs(t *testing.T) {
	t.Helper()
	old := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	t.Cleanup(func() { slog.SetDefault(old) })
}

// serve sends one GET request through h and returns the recorded response.
func serve(h http.Handler) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/anything", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRecoverPanicsReturns500(t *testing.T) {
	quietLogs(t)

	panicky := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("secret internal detail")
	})

	rec := serve(recoverPanics(panicky))

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	if strings.Contains(rec.Body.String(), "secret internal detail") {
		t.Errorf("body %q leaks the panic value", rec.Body.String())
	}
}

func TestRecoverPanicsLeavesNormalResponsesAlone(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte("hello"))
	})

	rec := serve(recoverPanics(ok))

	if rec.Code != http.StatusCreated || rec.Body.String() != "hello" {
		t.Errorf("got %d %q, want %d %q", rec.Code, rec.Body.String(), http.StatusCreated, "hello")
	}
}

func TestRecoverPanicsKeepsServing(t *testing.T) {
	quietLogs(t)

	// Panics only on the first request, to prove the same wrapped handler
	// still works afterwards.
	calls := 0
	flaky := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			panic("first request fails")
		}
		w.WriteHeader(http.StatusOK)
	})
	h := recoverPanics(flaky)

	if got := serve(h).Code; got != http.StatusInternalServerError {
		t.Fatalf("first request: status = %d, want %d", got, http.StatusInternalServerError)
	}
	if got := serve(h).Code; got != http.StatusOK {
		t.Errorf("second request: status = %d, want %d", got, http.StatusOK)
	}
}

func TestRecoverPanicsRepanicsOnErrAbortHandler(t *testing.T) {
	abort := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic(http.ErrAbortHandler)
	})

	// Catch the panic that recoverPanics should pass on.
	defer func() {
		if p := recover(); p != http.ErrAbortHandler {
			t.Errorf("recovered %v, want http.ErrAbortHandler to be re-panicked", p)
		}
	}()

	serve(recoverPanics(abort))
	t.Error("serve returned normally; want a panic")
}
