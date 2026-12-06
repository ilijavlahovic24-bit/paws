package main

import (
	"strings"
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	v := &validator{maxFuture: 5 * time.Minute, maxAge: 30 * 24 * time.Hour, now: func() time.Time { return now }}

	ok := UsageEvent{EventID: "e1", Meter: "api_calls", Quantity: 5, EventTime: now}
	tests := []struct {
		name   string
		mutate func(*UsageEvent)
		want   string
	}{
		{"ispravan", func(e *UsageEvent) {}, ""},
		{"prazan id", func(e *UsageEvent) { e.EventID = "" }, "event_id"},
		{"dug id", func(e *UsageEvent) { e.EventID = strings.Repeat("a", 129) }, "128"},
		{"loš meter", func(e *UsageEvent) { e.Meter = "API calls" }, "meter"},
		{"quantity 0", func(e *UsageEvent) { e.Quantity = 0 }, "quantity"},
		{"quantity negativan", func(e *UsageEvent) { e.Quantity = -1 }, "quantity"},
		{"budućnost", func(e *UsageEvent) { e.EventTime = now.Add(10 * time.Minute) }, "budućnosti"},
		{"prestar", func(e *UsageEvent) { e.EventTime = now.Add(-31 * 24 * time.Hour) }, "stariji"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := ok
			tc.mutate(&e)
			got := v.validate(e)
			if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
				t.Fatalf("got %q, want sadrži %q", got, tc.want)
			}
		})
	}
}
