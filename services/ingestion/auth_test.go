package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAuthCache(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var in struct{ Key string }
		json.NewDecoder(r.Body).Decode(&in)
		if in.Key != "paws_live_a_b" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"tenant_id":"ten_1"}`))
	}))
	defer srv.Close()

	now := time.Now()
	a := newAuthenticator(srv.URL, "admin")
	a.now = func() time.Time { return now }
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		tid, err := a.authenticate(ctx, "paws_live_a_b")
		if err != nil || tid != "ten_1" {
			t.Fatalf("got %q %v", tid, err)
		}
	}
	if calls != 1 {
		t.Fatalf("očekivan 1 poziv (keš), bilo %d", calls)
	}

	now = now.Add(31 * time.Second)
	a.authenticate(ctx, "paws_live_a_b")
	if calls != 2 {
		t.Fatalf("posle TTL očekivan novi poziv, ukupno %d", calls)
	}

	if _, err := a.authenticate(ctx, "paws_live_x_y"); err != errUnauthorized {
		t.Fatalf("očekivan errUnauthorized, dobijeno %v", err)
	}
}
