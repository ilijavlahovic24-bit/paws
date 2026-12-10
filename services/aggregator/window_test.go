package main

import (
	"testing"
	"time"
)

func TestBucketStart(t *testing.T) {
	belgrade := time.FixedZone("CET", 3600)
	tests := []struct {
		name string
		in   time.Time
		want time.Time
	}{
		{"middle of the hour", time.Date(2026, 12, 9, 14, 37, 12, 500, time.UTC),
			time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC)},
		{"exactly at the start of the hour", time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC),
			time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC)},
		{"one nanosecond before the next hour", time.Date(2026, 12, 9, 14, 59, 59, 999999999, time.UTC),
			time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC)},
		{"different timezone", time.Date(2026, 12, 9, 15, 30, 0, 0, belgrade),
			time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC)},
		{"crossing midnight", time.Date(2026, 12, 9, 23, 59, 0, 0, time.UTC),
			time.Date(2026, 12, 9, 23, 0, 0, 0, time.UTC)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := bucketStart(tc.in)
			if !got.Equal(tc.want) || got.Location() != time.UTC {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
