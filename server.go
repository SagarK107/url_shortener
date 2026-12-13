package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
)

type Server struct {
	store     Store
	baseURL   string
	templates *template.Template
}

// resultData is what the "result" fragment shows: either an error or a link.
type resultData struct {
	ShortURL    string
	OriginalURL string
	Error       string
}

func NewServer(store Store, baseURL string) *Server {
	return &Server{
		store:     store,
		baseURL:   baseURL,
		templates: template.Must(template.ParseFS(webFS, "templates/*.html")),
	}
}

func (srv *Server) shorten(w http.ResponseWriter, req *http.Request) {

	req.Body = http.MaxBytesReader(w, req.Body, 1048576)

	var urlBody urlBody

	err := json.NewDecoder(req.Body).Decode(&urlBody)

	if err != nil {
		slog.Error("Error Decoding JSON: Invalid JSON", "err", err)
		http.Error(w, "Error Decoding JSON: Invalid JSON sent.", http.StatusBadRequest)
		return
	}

	code, isShortURLExisting, normalizedURL, err := srv.createLink(req.Context(), urlBody.Url)

	if err != nil {
		if errors.Is(err, ErrInvalidURL) {

			http.Error(w, err.Error(), http.StatusBadRequest)

		} else {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}

		return

	}

	shortURL := fmt.Sprintf("%s/%s", srv.baseURL, code)
	response := shortenBody{
		ShortURL:    shortURL,
		OriginalURL: normalizedURL,
	}

	w.Header().Set("Content-Type", "application/json")
	if isShortURLExisting {
		w.WriteHeader(http.StatusOK)
	} else {
		w.WriteHeader(http.StatusCreated)
	}

	err = json.NewEncoder(w).Encode(response)

	if err != nil {
		// Headers are already sent, so we can't change the response.
		// Record it for ourselves instead.
		slog.Error("writing shorten response", "err", err)
	}
}

func (srv *Server) redirect(w http.ResponseWriter, req *http.Request) {

	shortenedURL := req.PathValue("shortenedURL")

	originalURL, ok, err := srv.store.Lookup(req.Context(), shortenedURL)

	// Check err first: when the lookup itself failed, ok means nothing.
	if err != nil {
		slog.Error("lookup error", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	if !ok {
		http.Error(w, "The requested URL does not exist", http.StatusNotFound)
		return

	}

	http.Redirect(w, req, originalURL, http.StatusTemporaryRedirect)
}

func (srv *Server) newMux() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", health)
	mux.HandleFunc("POST /shorten", srv.shorten)   // JSON API (curl, Postman)
	mux.HandleFunc("POST /links", srv.shortenForm) // HTML fragment for the HTMX form
	mux.HandleFunc("GET /{shortenedURL}", srv.redirect)
	mux.HandleFunc("GET /{$}", srv.home) // {$}: exactly "/", not a catch-all

	// Files sent to the browser unchanged (htmx.min.js, later CSS). The URL
	// /static/htmx.min.js is looked up as static/htmx.min.js inside webFS,
	// so the folder name and the URL prefix must match.
	mux.Handle("GET /static/", http.FileServerFS(webFS))
	return recoverPanics(mux)
}

func (srv *Server) home(w http.ResponseWriter, req *http.Request) {

	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	err := srv.templates.ExecuteTemplate(w, "index.html", nil)

	if err != nil {
		slog.Error("rendering home page", "err", err) // too late to send a 500, the page has started
	}

}

func (srv *Server) createLink(ctx context.Context, url string) (code string, isShortURLExisting bool, normalizedURL string, err error) {
	normalizedURL, err = normalizeURL(url)

	if err != nil {

		return "", false, "", fmt.Errorf("%w: %w", ErrInvalidURL, err)

	}

	err = validateURL(normalizedURL)

	if err != nil {

		return "", false, "", fmt.Errorf("%w: %w", ErrInvalidURL, err)
	}

	code, isShortURLExisting, err = srv.store.GetOrCreate(ctx, normalizedURL)

	if err != nil {
		slog.Error("getOrCreate error", "err", err.Error())

		return "", false, "", ErrInternalServerError
	}

	return code, isShortURLExisting, normalizedURL, nil
}

func (srv *Server) shortenForm(w http.ResponseWriter, req *http.Request) {
	req.Body = http.MaxBytesReader(w, req.Body, 1048576) // this is to prevent large bodies from causing DOS attacks
	url := req.FormValue("url")

	code, isShortURLExisting, normalizedURL, err := srv.createLink(req.Context(), url)
	var statusCode int
	var response resultData
	if errors.Is(err, ErrInvalidURL) {
		// The user's mistake: show them the reason. Fields left out
		// (ShortURL, OriginalURL) get their zero value, "".
		statusCode = http.StatusUnprocessableEntity
		response = resultData{Error: err.Error()}

	} else if err != nil {
		// Our failure: createLink already logged the details, so the
		// user gets a generic message with no internals.
		statusCode = http.StatusInternalServerError
		response = resultData{Error: "Something went wrong. Please try again."}

	} else {
		statusCode = http.StatusCreated // a new link was made
		if isShortURLExisting {
			statusCode = http.StatusOK // the link already existed
		}
		response = resultData{
			ShortURL:    srv.baseURL + "/" + code, // the full link, not just the code
			OriginalURL: normalizedURL,
		}
	}

	// Order matters: headers first, then the status, then the body.
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(statusCode)

	err = srv.templates.ExecuteTemplate(w, "result", response)
	if err != nil {
		// The status is already sent, so all we can do is record it.
		slog.Error("rendering result fragment", "err", err)
	}
}
