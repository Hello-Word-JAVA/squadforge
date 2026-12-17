package registry

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSpringCompatibleRouterHandlesDifferingWildcardNamesAndLiteralPriority(t *testing.T) {
	reg := New()
	reg.Handle(RouteMeta{LedgerID: "r1", Method: "GET", Path: "/api/workspaces/all"}, "/api/workspaces/all", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("all"))
	})
	reg.Handle(RouteMeta{LedgerID: "r2", Method: "GET", Path: "/api/workspaces/{id}"}, "/api/workspaces/{id}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("id=" + PathParam(r, "id")))
	})
	reg.Handle(RouteMeta{LedgerID: "r3", Method: "GET", Path: "/api/workspaces/{workspaceId}/members"}, "/api/workspaces/{workspaceId}/members", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ws=" + PathParam(r, "workspaceId")))
	})

	h := reg.Handler()

	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, httptest.NewRequest("GET", "/api/workspaces/all", nil))
	if rec1.Body.String() != "all" {
		t.Fatalf("literal route should beat wildcard, got %q", rec1.Body.String())
	}

	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest("GET", "/api/workspaces/42", nil))
	if rec2.Body.String() != "id=42" {
		t.Fatalf("expected id=42, got %q", rec2.Body.String())
	}

	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, httptest.NewRequest("GET", "/api/workspaces/99/members", nil))
	if rec3.Body.String() != "ws=99" {
		t.Fatalf("expected ws=99, got %q", rec3.Body.String())
	}
}
