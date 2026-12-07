package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakePub struct {
	tenant string
	events []UsageEvent
	err    error
}

func (f *fakePub) publish(_ context.Context, tenantID string, events []UsageEvent) error {
	if f.err != nil {
		return f.err
	}
	f.tenant = tenantID
	f.events = append(f.events, events...)
	return nil
}
func (f *fakePub) close() {}

func newTestAPI(t *testing.T, pub *fakePub, burst float64) *api {
	cp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Key string }
		json.NewDecoder(r.Body).Decode(&in)
		if in.Key != "paws_live_a_b" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"tenant_id":"ten_1"}`))
	}))
	t.Cleanup(cp.Close)

	return &api{
		auth:    newAuthenticator(cp.URL, "admin"),
		limiter: newRateLimiter(0, burst), // rate 0: bez dopunjavanja tokom testa
		val:     newValidator(),
		pub:     pub,
	}
}

func post(a *api, key, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1/events", strings.NewReader(body))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	a.routes().ServeHTTP(rec, req)
	return rec
}

func ev(id, meter string) string {
	ts := time.Now().UTC().Format(time.RFC3339)
	return `{"event_id":"` + id + `","meter":"` + meter + `","quantity":1,"event_time":"` + ts + `"}`
}

func TestHandleEvents(t *testing.T) {
	t.Run("bez ključa 401", func(t *testing.T) {
		a := newTestAPI(t, &fakePub{}, 100)
		if got := post(a, "", `{"events":[`+ev("e1", "m")+`]}`).Code; got != 401 {
			t.Fatalf("got %d", got)
		}
	})

	t.Run("pogrešan ključ 401", func(t *testing.T) {
		a := newTestAPI(t, &fakePub{}, 100)
		if got := post(a, "paws_live_x_y", `{"events":[`+ev("e1", "m")+`]}`).Code; got != 401 {
			t.Fatalf("got %d", got)
		}
	})

	t.Run("prazan batch 400", func(t *testing.T) {
		a := newTestAPI(t, &fakePub{}, 100)
		if got := post(a, "paws_live_a_b", `{"events":[]}`).Code; got != 400 {
			t.Fatalf("got %d", got)
		}
	})

	t.Run("loš JSON 400", func(t *testing.T) {
		a := newTestAPI(t, &fakePub{}, 100)
		if got := post(a, "paws_live_a_b", `{nije json`).Code; got != 400 {
			t.Fatalf("got %d", got)
		}
	})

	t.Run("delimično odbijanje", func(t *testing.T) {
		pub := &fakePub{}
		a := newTestAPI(t, pub, 100)
		rec := post(a, "paws_live_a_b", `{"events":[`+ev("e1", "api_calls")+`,`+ev("e2", "LOS")+`]}`)
		if rec.Code != 200 {
			t.Fatalf("got %d", rec.Code)
		}
		var out struct {
			Accepted int         `json:"accepted"`
			Rejected []rejection `json:"rejected"`
		}
		json.NewDecoder(rec.Body).Decode(&out)
		if out.Accepted != 1 || len(out.Rejected) != 1 || out.Rejected[0].EventID != "e2" {
			t.Fatalf("odgovor: %+v", out)
		}
		if pub.tenant != "ten_1" || len(pub.events) != 1 || pub.events[0].EventID != "e1" {
			t.Fatalf("publisher: %+v", pub)
		}
	})

	t.Run("rate limit 429", func(t *testing.T) {
		a := newTestAPI(t, &fakePub{}, 3)
		body := `{"events":[` + ev("e1", "m") + `,` + ev("e2", "m") + `,` + ev("e3", "m") + `]}`
		if got := post(a, "paws_live_a_b", body).Code; got != 200 {
			t.Fatalf("prvi: %d", got)
		}
		rec := post(a, "paws_live_a_b", `{"events":[`+ev("e4", "m")+`]}`)
		if rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
			t.Fatalf("drugi: %d", rec.Code)
		}
	})

	t.Run("Kafka pala 503", func(t *testing.T) {
		a := newTestAPI(t, &fakePub{err: errors.New("kafka down")}, 100)
		if got := post(a, "paws_live_a_b", `{"events":[`+ev("e1", "m")+`]}`).Code; got != 503 {
			t.Fatalf("got %d", got)
		}
	})
}
