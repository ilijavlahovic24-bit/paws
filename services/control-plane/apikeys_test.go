package main

import "testing"

func TestKeyRoundTrip(t *testing.T) {
	full, prefix, hash, err := newKey("live")
	if err != nil {
		t.Fatal(err)
	}
	p, s, err := parseKey(full)
	if err != nil || p != prefix {
		t.Fatalf("parse: %v %q", err, p)
	}
	if !secretMatches(s, hash) {
		t.Fatal("tajna se ne poklapa")
	}
	if secretMatches("pogresno", hash) {
		t.Fatal("pogrešna tajna prošla")
	}
	if _, _, err := parseKey("smece"); err == nil {
		t.Fatal("očekivana greška")
	}
}
