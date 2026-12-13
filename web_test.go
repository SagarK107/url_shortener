package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// get sends a GET for path through the real router (newMux), so these tests
// check the routes as well as the handlers.
func get(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	srv := NewServer(NewMemoryStore(), testBaseURL)
	w := httptest.NewRecorder()
	srv.newMux().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestHomePage(t *testing.T) {
	w := get(t, "/")

	if w.Code != http.StatusOK {
		t.Fatalf("GET /: status = %d, want %d", w.Code, http.StatusOK)
	}
	if ct := w.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q, want %q", ct, "text/html; charset=utf-8")
	}
	if body := w.Body.String(); !strings.Contains(body, "<h1>URL Shortener</h1>") {
		t.Errorf("body does not contain the page heading:\n%s", body)
	}
}

// TestHomePageAssetsLoad follows every src="..." and href="..." on the home
// page and checks the server actually serves it. This catches a template that
// points at a path no route answers (e.g. "../script/htmx.min.js"), or a
// stylesheet that was never built or committed.
func TestHomePageAssetsLoad(t *testing.T) {
	body := get(t, "/").Body.String()

	assets := regexp.MustCompile(`(?:src|href)="([^"]+)"`).FindAllStringSubmatch(body, -1)
	if len(assets) < 2 {
		t.Fatalf("found %d assets on the home page, want at least htmx and the stylesheet", len(assets))
	}

	for _, match := range assets {
		path := match[1]
		if w := get(t, path); w.Code != http.StatusOK {
			t.Errorf("asset %q: status = %d, want %d", path, w.Code, http.StatusOK)
		}
	}
}

func TestStaticServesHTMX(t *testing.T) {
	w := get(t, "/static/htmx.min.js")

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	// Browsers refuse to run a script served with a non-JavaScript type.
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Errorf("Content-Type = %q, want a JavaScript type", ct)
	}
	if !strings.Contains(w.Body.String(), "htmx") {
		t.Error("body does not look like htmx")
	}
}

// Only the exact path "/" is the home page. If the route were the prefix
// pattern "GET /" instead of "GET /{$}", these would show the home page.
func TestUnknownPathsAre404(t *testing.T) {
	for _, path := range []string{"/a/b", "/static/missing.js", "/templates/index.html"} {
		if w := get(t, path); w.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want %d", path, w.Code, http.StatusNotFound)
		}
	}
}

// postForm submits rawURL to POST /links the way the browser form does.
func postForm(t *testing.T, srv *Server, rawURL string) *httptest.ResponseRecorder {
	t.Helper()
	// url.Values.Encode builds "url=https%3A%2F%2Fgo.dev", escaping as needed.
	body := url.Values{"url": {rawURL}}.Encode()
	req := httptest.NewRequest(http.MethodPost, "/links", strings.NewReader(body))
	// Browsers send this header with forms automatically. Without it,
	// req.FormValue ignores the body and every test would see an empty URL.
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	srv.newMux().ServeHTTP(w, req)
	return w
}

// TestHomePageFormTargetExists follows the form's hx-post="..." and checks a
// POST route answers it. This catches a form pointing at a route that was
// never registered (which gives 404 or 405).
func TestHomePageFormTargetExists(t *testing.T) {
	body := get(t, "/").Body.String()

	match := regexp.MustCompile(`hx-post="([^"]+)"`).FindStringSubmatch(body)
	if match == nil {
		t.Fatal(`home page has no form with hx-post="..."`)
	}
	target := match[1]

	srv := NewServer(NewMemoryStore(), testBaseURL)
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader("url=https%3A%2F%2Fgo.dev"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	srv.newMux().ServeHTTP(w, req)

	if w.Code == http.StatusNotFound || w.Code == http.StatusMethodNotAllowed {
		t.Errorf("form posts to %q, but POST %s gave status %d", target, target, w.Code)
	}
}

func TestShortenFormCreatesLink(t *testing.T) {
	srv := NewServer(NewMemoryStore(), testBaseURL)

	w := postForm(t, srv, "https://go.dev")

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body %q", w.Code, http.StatusCreated, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q, want %q", ct, "text/html; charset=utf-8")
	}
	body := w.Body.String()
	// The full short link (base URL + code), as a clickable link.
	if !strings.Contains(body, `href="`+testBaseURL+"/") {
		t.Errorf("body has no link starting with %q:\n%s", testBaseURL+"/", body)
	}
	if !strings.Contains(body, "https://go.dev") {
		t.Errorf("body does not show the original URL:\n%s", body)
	}
	// This endpoint returns only HTML. A JSON key here means the handler
	// also wrote the JSON API's response.
	if strings.Contains(body, "short_url") {
		t.Errorf("body contains JSON:\n%s", body)
	}
}

func TestShortenFormSameURLTwice(t *testing.T) {
	srv := NewServer(NewMemoryStore(), testBaseURL)

	first := postForm(t, srv, "https://go.dev")
	second := postForm(t, srv, "https://go.dev")

	if first.Code != http.StatusCreated || second.Code != http.StatusOK {
		t.Errorf("statuses = %d then %d, want %d then %d",
			first.Code, second.Code, http.StatusCreated, http.StatusOK)
	}
	// Same URL, same code, so the two fragments must be identical.
	if first.Body.String() != second.Body.String() {
		t.Errorf("second fragment differs from the first:\n%s\n---\n%s", first.Body, second.Body)
	}
}

func TestShortenFormInvalidURL(t *testing.T) {
	tests := []struct {
		name, input string
		wantReason  error // the specific reason the user must see
	}{
		{"unsupported scheme", "ftp://go.dev", ErrSchemeMustBeHTTPOrHTTPS},
		{"empty", "", ErrNoEmptyURLs},
		{"missing host", "https://", ErrMissingHost},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := &spyStore{Store: NewMemoryStore()}
			srv := NewServer(store, testBaseURL)

			w := postForm(t, srv, test.input)

			if w.Code != http.StatusUnprocessableEntity {
				t.Errorf("status = %d, want %d", w.Code, http.StatusUnprocessableEntity)
			}
			body := w.Body.String()
			if !strings.Contains(body, test.wantReason.Error()) {
				t.Errorf("body does not explain the reason %q:\n%s", test.wantReason, body)
			}
			if !strings.Contains(body, `role="alert"`) {
				t.Errorf("error is not marked role=\"alert\":\n%s", body)
			}
			if strings.Contains(body, "href=") {
				t.Errorf("error fragment contains a link:\n%s", body)
			}
			if store.createCalls != 0 {
				t.Errorf("invalid URL reached the store (%d GetOrCreate calls)", store.createCalls)
			}
		})
	}
}

// When the store fails, the user gets a generic message: no internal details.
func TestShortenFormStoreFailure(t *testing.T) {
	quietLogs(t)
	store := NewMemoryStore()
	// Every new code is "aaaaaaa", so the second URL can never find a free
	// code and GetOrCreate returns ErrNoFreeCode.
	store.generateCode = func(int) (string, error) { return "aaaaaaa", nil }
	srv := NewServer(store, testBaseURL)

	if w := postForm(t, srv, "https://go.dev"); w.Code != http.StatusCreated {
		t.Fatalf("first URL: status = %d, want %d", w.Code, http.StatusCreated)
	}
	w := postForm(t, srv, "https://example.com")

	if w.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", w.Code, http.StatusInternalServerError)
	}
	body := w.Body.String()
	if !strings.Contains(body, "Something went wrong") {
		t.Errorf("body has no generic error message:\n%s", body)
	}
	if strings.Contains(body, ErrNoFreeCode.Error()) {
		t.Errorf("body leaks the internal error:\n%s", body)
	}
}

// The fragment echoes the user's URL back into the page, which is exactly
// where cross-site scripting (XSS) happens. html/template must escape it.
func TestShortenFormEscapesHTML(t *testing.T) {
	srv := NewServer(NewMemoryStore(), testBaseURL)

	w := postForm(t, srv, "https://example.com/?q=<script>alert(1)</script>")

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body %q", w.Code, http.StatusCreated, w.Body.String())
	}
	body := w.Body.String()
	if strings.Contains(body, "<script>") {
		t.Errorf("a raw <script> tag reached the page:\n%s", body)
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Errorf("expected the tag to be escaped as &lt;script&gt;:\n%s", body)
	}
}
