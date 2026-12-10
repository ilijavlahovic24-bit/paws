package main

import (
	"testing"
	"time"
)

func TestIsLate(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	lateness := 24 * time.Hour

	tests := []struct {
		name string
		at   time.Time
		want bool
	}{
		{"just happened", now, false},
		{"1 hour ago", now.Add(-time.Hour), false},
		{"exactly at the boundary (24h)", now.Add(-24 * time.Hour), false},
		{"1 second over the boundary", now.Add(-24*time.Hour - time.Second), true},
		{"3 days ago", now.Add(-72 * time.Hour), true},
		{"in the future", now.Add(time.Minute), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isLate(tc.at, now, lateness); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
