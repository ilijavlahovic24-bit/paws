package main

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestParseOrigins(t *testing.T) {
	got, err := parseOrigins(" http://localhost:5173/ , https://app.example.com ,")
	if err != nil || !reflect.DeepEqual(got, []string{"http://localhost:5173", "https://app.example.com"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	if got, err := parseOrigins(""); err != nil || len(got) != 0 {
		t.Fatalf("empty list must be valid: %v, %v", got, err)
	}
	for _, bad := range []string{"*", "localhost:5173", "ftp://example.com", "http://example.com/path", "not a url"} {
		if _, err := parseOrigins(bad); err == nil {
			t.Fatalf("%q must be rejected", bad)
		}
	}
}

func TestCORS(t *testing.T) {
	reached := 0
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached++
		w.WriteHeader(http.StatusOK)
	})
	allowed := corsMiddleware([]string{"http://localhost:5173"}, next)
	closed := corsMiddleware(nil, next)

	do := func(h http.Handler, method, origin string, headers map[string]string) *httptest.ResponseRecorder {
		reached = 0
		req := httptest.NewRequest(method, "/v1/me", nil)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	preflight := map[string]string{
		"Access-Control-Request-Method":  "GET",
		"Access-Control-Request-Headers": "authorization",
	}

	t.Run("no Origin header passes through untouched", func(t *testing.T) {
		rec := do(allowed, "GET", "", nil)
		if rec.Code != 200 || reached != 1 || rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("code=%d reached=%d headers=%v", rec.Code, reached, rec.Header())
		}
	})
	t.Run("allowed origin gets its own origin echoed back", func(t *testing.T) {
		rec := do(allowed, "GET", "http://localhost:5173", nil)
		if rec.Header().Get("Access-Control-Allow-Origin") != "http://localhost:5173" || reached != 1 {
			t.Fatalf("headers=%v reached=%d", rec.Header(), reached)
		}
		if !strings.Contains(rec.Header().Get("Vary"), "Origin") {
			t.Fatal("Vary: Origin is missing")
		}
		if rec.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Fatal("credentials must not be allowed")
		}
	})
	t.Run("other origin gets no CORS headers", func(t *testing.T) {
		rec := do(allowed, "GET", "https://evil.example", nil)
		if rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("headers=%v", rec.Header())
		}
	})
	t.Run("preflight from an allowed origin is answered without reaching the handler", func(t *testing.T) {
		rec := do(allowed, "OPTIONS", "http://localhost:5173", preflight)
		if rec.Code != 204 || reached != 0 {
			t.Fatalf("code=%d reached=%d", rec.Code, reached)
		}
		if !strings.Contains(rec.Header().Get("Access-Control-Allow-Methods"), "DELETE") ||
			!strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Authorization") {
			t.Fatalf("headers=%v", rec.Header())
		}
	})
	t.Run("preflight from another origin is refused", func(t *testing.T) {
		rec := do(allowed, "OPTIONS", "https://evil.example", preflight)
		if rec.Code != 403 || reached != 0 {
			t.Fatalf("code=%d reached=%d", rec.Code, reached)
		}
	})
	t.Run("OPTIONS without preflight headers is forwarded", func(t *testing.T) {
		do(allowed, "OPTIONS", "http://localhost:5173", nil)
		if reached != 1 {
			t.Fatalf("reached=%d", reached)
		}
	})
	t.Run("empty allow-list never adds headers", func(t *testing.T) {
		rec := do(closed, "GET", "http://localhost:5173", nil)
		if rec.Header().Get("Access-Control-Allow-Origin") != "" || reached != 1 {
			t.Fatalf("headers=%v reached=%d", rec.Header(), reached)
		}
	})
}
