package main

import (
	"log/slog"
	"net/http"
	"runtime/debug"
)

// recoverPanics wraps next so that a panic inside any handler becomes a
// logged error and a generic 500 response, instead of a dropped connection.
func recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Deferred functions still run while a panic unwinds the stack,
		// so this is the one place we get a chance to catch it.
		defer func() {
			p := recover() // nil unless a panic is in progress
			if p == nil {
				return // the handler finished normally
			}

			// net/http panics with this value on purpose to abort a
			// response. It is not a bug, so let the server handle it.
			if p == http.ErrAbortHandler {
				panic(p)
			}

			slog.Error("panic in handler",
				"panic", p,
				"method", r.Method,
				"path", r.URL.Path,
				"stack", string(debug.Stack()),
			)

			// Same generic message as other 500s: never send the panic
			// value to the client. If the handler already wrote a status
			// before panicking, this cannot change it (Go logs a
			// "superfluous WriteHeader" warning instead).
			http.Error(w, "internal server error", http.StatusInternalServerError)
		}()

		next.ServeHTTP(w, r)
	})
}
