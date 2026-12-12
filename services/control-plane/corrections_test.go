package main

import (
	"testing"
	"time"
)

func TestComputeCorrections(t *testing.T) {
	plan := PricePlan{Currency: "USD", BaseFee: 4900, Prices: []MeterPrice{{Meter: "api_calls", Tiers: apiTiers}}}
	nov := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	dec := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	key := func(p time.Time) billedKey { return billedKey{p.Unix(), "api_calls"} }

	t.Run("late usage creates a correction", func(t *testing.T) {
		billed := map[billedKey]billedVal{key(nov): {25000, 7500}}
		got, err := computeCorrections(plan, []periodUsage{{nov, map[string]int64{"api_calls": 30000}}}, billed)
		if err != nil {
			t.Fatal(err)
		}
		// 30000 calls cost 8500 (1000 free, 9000*0.5, 20000*0.2); 8500 - 7500 = 1000.
		if len(got) != 1 || got[0].Quantity != 5000 || got[0].Amount != 1000 || !got[0].Period.Equal(nov) {
			t.Fatalf("got %+v", got)
		}
		if got[0].Description != "Correction 2026-11: api_calls (+5000 units)" {
			t.Fatalf("description: %q", got[0].Description)
		}
	})

	t.Run("unchanged usage gives nothing", func(t *testing.T) {
		billed := map[billedKey]billedVal{key(nov): {25000, 7500}}
		got, _ := computeCorrections(plan, []periodUsage{{nov, map[string]int64{"api_calls": 25000}}}, billed)
		if len(got) != 0 {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("extra usage inside the free tier costs nothing", func(t *testing.T) {
		billed := map[billedKey]billedVal{key(nov): {500, 0}}
		got, _ := computeCorrections(plan, []periodUsage{{nov, map[string]int64{"api_calls": 800}}}, billed)
		if len(got) != 0 {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("already corrected is not corrected twice", func(t *testing.T) {
		billed := map[billedKey]billedVal{key(nov): {30000, 8500}} // original + earlier correction
		got, _ := computeCorrections(plan, []periodUsage{{nov, map[string]int64{"api_calls": 30000}}}, billed)
		if len(got) != 0 {
			t.Fatalf("got %+v", got)
		}
		// More late usage later: only the new difference is billed.
		got, _ = computeCorrections(plan, []periodUsage{{nov, map[string]int64{"api_calls": 31000}}}, billed)
		if len(got) != 1 || got[0].Quantity != 1000 || got[0].Amount != 200 { // 8700 - 8500
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("deterministic order, oldest period first", func(t *testing.T) {
		periods := []periodUsage{
			{dec, map[string]int64{"api_calls": 3000}}, // 1000 free + 2000*0.5 = 1000
			{nov, map[string]int64{"api_calls": 2000}}, // 1000 free + 1000*0.5 = 500
		}
		got, _ := computeCorrections(plan, periods, map[billedKey]billedVal{})
		if len(got) != 2 || !got[0].Period.Equal(nov) || got[0].Amount != 500 ||
			!got[1].Period.Equal(dec) || got[1].Amount != 1000 {
			t.Fatalf("got %+v", got)
		}
	})
}
