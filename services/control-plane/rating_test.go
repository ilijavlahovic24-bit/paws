package main

import (
	"errors"
	"math"
	"reflect"
	"testing"
)

func up(v int64) *int64 { return &v }

// 1000 free, then 0.5 cent up to 10 000, then 0.2 cent.
var apiTiers = []Tier{
	{UpTo: up(1000), UnitPrice: 0},
	{UpTo: up(10000), UnitPrice: 500_000},
	{UpTo: nil, UnitPrice: 200_000},
}

func TestRateLineGolden(t *testing.T) {
	tests := []struct {
		name      string
		tiers     []Tier
		qty       int64
		wantMicro int64
		wantAmt   int64
	}{
		{"zero usage", apiTiers, 0, 0, 0},
		{"inside free allowance", apiTiers, 500, 0, 0},
		{"exactly the free allowance", apiTiers, 1000, 0, 0},
		{"first paid unit (0.5 cent rounds up)", apiTiers, 1001, 500_000, 1},
		{"exactly the end of tier 2", apiTiers, 10000, 4_500_000_000, 4500},
		{"into tier 3", apiTiers, 25000, 7_500_000_000, 7500},
		{"rounds down", []Tier{{nil, 400_000}}, 1, 400_000, 0},
		{"rounds up", []Tier{{nil, 400_000}}, 2, 800_000, 1},
		{"half rounds up (1.5 -> 2)", []Tier{{nil, 500_000}}, 3, 1_500_000, 2},
		// Rounding per tier would give 0 + 0 = 0; rounding once on the line gives 1.
		{"rounded once, not per tier", []Tier{{up(1), 400_000}, {nil, 400_000}}, 2, 800_000, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := rateLine(tc.tiers, tc.qty)
			if err != nil {
				t.Fatal(err)
			}
			if got.AmountMicro != tc.wantMicro || got.Amount != tc.wantAmt {
				t.Fatalf("got micro=%d amount=%d, want micro=%d amount=%d",
					got.AmountMicro, got.Amount, tc.wantMicro, tc.wantAmt)
			}
		})
	}
}

func TestRateLineBreakdown(t *testing.T) {
	got, err := rateLine(apiTiers, 25000)
	if err != nil {
		t.Fatal(err)
	}
	want := []TierLine{
		{Tier: 0, Quantity: 1000, UnitPrice: 0, AmountMicro: 0},
		{Tier: 1, Quantity: 9000, UnitPrice: 500_000, AmountMicro: 4_500_000_000},
		{Tier: 2, Quantity: 15000, UnitPrice: 200_000, AmountMicro: 3_000_000_000},
	}
	if !reflect.DeepEqual(got.Tiers, want) {
		t.Fatalf("got %+v, want %+v", got.Tiers, want)
	}
}

func TestRateLineErrors(t *testing.T) {
	if _, err := rateLine(apiTiers, -1); !errors.Is(err, errNegativeQuantity) {
		t.Fatalf("negative quantity: %v", err)
	}
	if _, err := rateLine([]Tier{{nil, math.MaxInt64}}, 2); !errors.Is(err, errOverflow) {
		t.Fatalf("overflow: %v", err)
	}
	if _, err := rateLine(nil, 1); !errors.Is(err, errInvalidTiers) {
		t.Fatalf("no tiers: %v", err)
	}
}

func TestValidateTiers(t *testing.T) {
	tests := []struct {
		name  string
		tiers []Tier
		ok    bool
	}{
		{"valid", apiTiers, true},
		{"single open tier", []Tier{{nil, 5}}, true},
		{"empty", nil, false},
		{"equal bounds", []Tier{{up(10), 1}, {up(10), 2}, {nil, 3}}, false},
		{"decreasing bounds", []Tier{{up(10), 1}, {up(5), 2}, {nil, 3}}, false},
		{"zero bound", []Tier{{up(0), 1}, {nil, 3}}, false},
		{"last tier not open", []Tier{{up(10), 1}, {up(20), 2}}, false},
		{"open tier in the middle", []Tier{{nil, 1}, {nil, 2}}, false},
		{"negative price", []Tier{{up(10), -1}, {nil, 2}}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateTiers(tc.tiers)
			if tc.ok && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tc.ok && !errors.Is(err, errInvalidTiers) {
				t.Fatalf("expected errInvalidTiers, got %v", err)
			}
		})
	}
}

func TestRatePlanGolden(t *testing.T) {
	plan := PricePlan{
		Currency: "USD",
		BaseFee:  4900, // 49.00
		Prices: []MeterPrice{
			{Meter: "storage_gb", Tiers: []Tier{{nil, 10_000_000}}}, // 10 cents per GB
			{Meter: "api_calls", Tiers: apiTiers},
		},
	}
	usage := map[string]int64{"api_calls": 25000, "storage_gb": 3, "unpriced_meter": 99}

	got, err := ratePlan(plan, usage)
	if err != nil {
		t.Fatal(err)
	}
	wantAmounts := []int64{4900, 7500, 30} // base fee, api_calls, storage_gb (sorted by meter)
	if len(got.Lines) != len(wantAmounts) {
		t.Fatalf("got %d lines: %+v", len(got.Lines), got.Lines)
	}
	for i, w := range wantAmounts {
		if got.Lines[i].Amount != w {
			t.Fatalf("line %d: got %d, want %d", i, got.Lines[i].Amount, w)
		}
	}
	if got.Total != 12430 {
		t.Fatalf("total: got %d, want 12430", got.Total)
	}
	if got.Lines[1].Meter != "api_calls" || got.Lines[2].Meter != "storage_gb" {
		t.Fatalf("unexpected line order: %+v", got.Lines)
	}
}

func TestRatePlanErrors(t *testing.T) {
	dup := PricePlan{Prices: []MeterPrice{{"m", apiTiers}, {"m", apiTiers}}}
	if _, err := ratePlan(dup, nil); !errors.Is(err, errInvalidPlan) {
		t.Fatalf("duplicate meter: %v", err)
	}
	if _, err := ratePlan(PricePlan{BaseFee: -1}, nil); !errors.Is(err, errInvalidPlan) {
		t.Fatalf("negative base fee: %v", err)
	}
}
