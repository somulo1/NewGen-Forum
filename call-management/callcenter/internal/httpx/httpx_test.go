package httpx

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMiddlewareAndErrors(t *testing.T) {
	var reqID string
	mux := http.NewServeMux()
	mux.HandleFunc("/fail", Wrap(func(w http.ResponseWriter, r *http.Request) error { reqID = RequestID(r); return errors.New("db down") }))
	mux.HandleFunc("/nope", Wrap(func(http.ResponseWriter, *http.Request) error { return NotFound("Call") }))
	mux.HandleFunc("/panic", func(http.ResponseWriter, *http.Request) { panic("boom") })
	h := Middleware([]string{"https://hub.example"})(mux)
	do := func(method, path, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if r := do("GET", "/fail", ""); r.Code != 500 || strings.Contains(r.Body.String(), "db down") || reqID == "" || r.Header().Get("X-Request-Id") != reqID {
		t.Fatalf("internal error: %d %s", r.Code, r.Body)
	}
	if r := do("GET", "/nope", "https://evil.example"); r.Code != 404 || r.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("not found: %d", r.Code)
	}
	if r := do("OPTIONS", "/nope", "https://hub.example"); r.Code != 204 || r.Header().Get("Access-Control-Allow-Origin") != "https://hub.example" {
		t.Fatalf("preflight: %d", r.Code)
	}
	if r := do("GET", "/panic", ""); r.Code != 500 || r.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("panic: %d", r.Code)
	}
	sw := &statusWriter{ResponseWriter: httptest.NewRecorder()}
	if sw.Unwrap() == nil {
		t.Fatal("unwrap")
	}
}
