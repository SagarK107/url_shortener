package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const maxURLLength = 2000 // length picked as 2000 for overly long urls

const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

type urlBody struct {
	Url string
}

type shortenBody struct {
	ShortURL    string `json:"short_url"`
	OriginalURL string `json:"original_url"`
}

func health(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(`{"status" : "UP"}`))
}

func main() {

	// A local .env file is optional; real environment variables always win.
	if err := loadDotEnv(); err != nil {
		log.Fatalf("reading .env file: %v", err)
	}

	// Fail fast: refuse to start with bad settings rather than serve broken links.
	config, err := loadConfig()
	if err != nil {
		log.Fatalf("invalid configuration: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Room for one value, so the goroutine below can always deliver its
	// result and finish, even after main has stopped listening.
	errCh := make(chan error, 1)

	store, err := NewSQLStore(ctx, config.DBPath)
	if err != nil {
		log.Fatalf("opening database: %v", err)
	}
	defer store.Close()
	srv := NewServer(store, config.BaseURL)

	addr := config.Addr()

	server := &http.Server{
		Addr:              addr,
		Handler:           srv.newMux(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// Claim the port first. Once Listen succeeds, "listening" is true; if the
	// port is taken, we exit here without ever printing it.
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("server failed: %v", err)
	}
	fmt.Printf("Server listening on %s (public URL %s)\n", addr, config.BaseURL)

	// Serve on the side. Serve blocks for as long as the server runs, so
	// main must not call it directly or it could never reach the select below.
	go func() {
		errCh <- server.Serve(listener)
	}()

	// Wait for whichever happens first: the server fails, or we are told to stop.
	select {
	case err := <-errCh:
		// Shutdown hasn't been called, so this is a real failure.
		if !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server failed: %v", err)
		}
		return

	case <-ctx.Done():
		stop() // restore default handling: a second Ctrl+C now force-quits
		slog.Info("shutting down; waiting up to 10s for in-flight requests")
	}

	// A fresh context: ctx is already cancelled, so anything built from it
	// would give Shutdown no time at all.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		slog.Error("shutdown did not finish cleanly", "err", err)
		return
	}
	slog.Info("server stopped cleanly")

}
