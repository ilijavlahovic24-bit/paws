package main

import (
	"testing"
	"time"
)

func TestRateLimiter(t *testing.T) {
	now := time.Now()
	l := newRateLimiter(10, 100)
	l.now = func() time.Time { return now }

	if !l.allow("a", 100) {
		t.Fatal("burst should go through")
	}
	if l.allow("a", 1) {
		t.Fatal("bucket is empty")
	}
	if !l.allow("b", 50) {
		t.Fatal("other tenant has their own bucket")
	}

	now = now.Add(2 * time.Second)
	if !l.allow("a", 20) {
		t.Fatal("after 2s there should be 20 tokens")
	}
	if l.allow("a", 1) {
		t.Fatal("bucket is empty")
	}

	now = now.Add(time.Hour)
	if l.allow("a", 101) {
		t.Fatal("should not exceed burst")
	}
}
