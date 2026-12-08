package main

import (
	"net/http"
	"net/http/httptest"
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

// TestHomePageScriptsLoad follows every <script src="..."> on the home page
// and checks the server actually serves it. This catches a template that
// points at a path no route answers (e.g. "../script/htmx.min.js").
func TestHomePageScriptsLoad(t *testing.T) {
	body := get(t, "/").Body.String()

	// Find the value of every src="..." attribute.
	srcs := regexp.MustCompile(`src="([^"]+)"`).FindAllStringSubmatch(body, -1)
	if len(srcs) == 0 {
		t.Fatal("home page has no <script src>; expected at least htmx")
	}

	for _, match := range srcs {
		src := match[1]
		w := get(t, src)
		if w.Code != http.StatusOK {
			t.Errorf("script %q: status = %d, want %d", src, w.Code, http.StatusOK)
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
