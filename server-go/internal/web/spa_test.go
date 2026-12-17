package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEmbeddedSPAServesIndexAndFallback(t *testing.T) {
	h := NewSPAHandler()

	// Root "/" serves index.html
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, httptest.NewRequest("GET", "/", nil))
	if rec1.Code != http.StatusOK || !strings.Contains(rec1.Body.String(), "<div id=\"root\"") {
		t.Fatalf("expected 200 index.html on /, got %d body=%q", rec1.Code, rec1.Body.String())
	}

	// Client route "/register" falls back to index.html
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest("GET", "/register", nil))
	if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), "<div id=\"root\"") {
		t.Fatalf("expected 200 SPA fallback on /register, got %d", rec2.Code)
	}

	// Missing /api/* must return 404, not index.html
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, httptest.NewRequest("GET", "/api/unknown", nil))
	if rec3.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on /api/unknown, got %d", rec3.Code)
	}
}
