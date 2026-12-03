// Package httpx holds the HTTP basics every handler shares: JSON replies, the error format Hub uses, safe body decoding
// and the middleware stack.
package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"time"
)

// Error is an expected failure with a stable code; anything else becomes a 500 without details.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func Err(status int, code, msg string) *Error { return &Error{status, code, msg} }
func Bad(msg string) *Error                   { return Err(400, "bad_request", msg) }
func Forbidden() *Error                       { return Err(403, "forbidden", "You do not have permission to do this.") }
func NotFound(what string) *Error             { return Err(404, "not_found", what+" not found.") }

type Handler func(w http.ResponseWriter, r *http.Request) error

func Wrap(h Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := h(w, r)
		if err == nil {
			return
		}
		var e *Error
		if errors.As(err, &e) {
			JSON(w, e.Status, map[string]any{"error": map[string]string{"code": e.Code, "message": e.Message}})
			return
		}
		slog.ErrorContext(r.Context(), "request failed", "path", r.URL.Path, "req", RequestID(r), "err", err)
		JSON(w, 500, map[string]any{"error": map[string]string{"code": "internal", "message": "Something went wrong."}})
	}
}

func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

// Decode reads one JSON object of at most max bytes and refuses unknown fields.
func Decode(r *http.Request, dst any, max int64) error {
	d := json.NewDecoder(io.LimitReader(r.Body, max+1))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return Bad("The request body is not valid.")
	}
	if d.More() {
		return Bad("The request body has extra content.")
	}
	return nil
}

type reqIDKey struct{}

func RequestID(r *http.Request) string { s, _ := r.Context().Value(reqIDKey{}).(string); return s }

func Middleware(origins []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return recoverer(securityHeaders(cors(origins, accessLog(next))))
	}
}

func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				slog.Error("panic", "path", r.URL.Path, "value", v)
				JSON(w, 500, map[string]any{"error": map[string]string{"code": "internal", "message": "Something went wrong."}})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func cors(origins []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o := r.Header.Get("Origin")
		if o != "" && slices.Contains(origins, o) {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", o)
			h.Set("Vary", "Origin")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Idempotency-Key")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
			h.Set("Access-Control-Max-Age", "600")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(204)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(c int)           { s.status = c; s.ResponseWriter.WriteHeader(c) }
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		id := hex.EncodeToString(b)
		w.Header().Set("X-Request-Id", id)
		r = r.WithContext(context.WithValue(r.Context(), reqIDKey{}, id))
		sw := &statusWriter{ResponseWriter: w, status: 200}
		start := time.Now()
		next.ServeHTTP(sw, r)
		slog.Info("http", "method", r.Method, "path", r.URL.Path, "status", sw.status, "ms", time.Since(start).Milliseconds(), "req", id)
	})
}
