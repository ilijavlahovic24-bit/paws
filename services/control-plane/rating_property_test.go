package main

import (
	"fmt"
	"reflect"
	"testing"

	"pgregory.net/rapid"
)

// genTiers generates valid tier lists: 1-5 tiers, increasing bounds, prices >= 0,
// last tier open-ended.
func genTiers() *rapid.Generator[[]Tier] {
	return rapid.Custom(func(t *rapid.T) []Tier {
		n := rapid.IntRange(1, 5).Draw(t, "tier count")
		tiers := make([]Tier, n)
		var prev int64
		for i := 0; i < n; i++ {
			price := rapid.Int64Range(0, 5_000_000).Draw(t, fmt.Sprintf("price %d", i))
			if i == n-1 {
				tiers[i] = Tier{UpTo: nil, UnitPrice: price}
				continue
			}
			prev += rapid.Int64Range(1, 100_000).Draw(t, fmt.Sprintf("width %d", i))
			bound := prev
			tiers[i] = Tier{UpTo: &bound, UnitPrice: price}
		}
		return tiers
	})
}

func mustRate(t *rapid.T, tiers []Tier, q int64) RatedLine {
	r, err := rateLine(tiers, q)
	if err != nil {
		t.Fatalf("rateLine(%d): %v", q, err)
	}
	return r
}

// The parts per tier always add up to the total quantity and the total amount.
func TestPropPartsAddUp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		tiers := genTiers().Draw(t, "tiers")
		q := rapid.Int64Range(0, 1_000_000).Draw(t, "quantity")
		r := mustRate(t, tiers, q)

		var sumQty, sumMicro int64
		for _, tl := range r.Tiers {
			sumQty += tl.Quantity
			sumMicro += tl.AmountMicro
		}
		if sumQty != q {
			t.Fatalf("tier quantities add up to %d, want %d", sumQty, q)
		}
		if sumMicro != r.AmountMicro {
			t.Fatalf("tier amounts add up to %d, want %d", sumMicro, r.AmountMicro)
		}
	})
}

// More usage never lowers the amount.
func TestPropMonotonic(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		tiers := genTiers().Draw(t, "tiers")
		q := rapid.Int64Range(0, 1_000_000).Draw(t, "quantity")
		extra := rapid.Int64Range(0, 1_000_000).Draw(t, "extra")
		a, b := mustRate(t, tiers, q), mustRate(t, tiers, q+extra)
		if b.AmountMicro < a.AmountMicro || b.Amount < a.Amount {
			t.Fatalf("amount dropped: q=%d -> %+v, q=%d -> %+v", q, a, q+extra, b)
		}
	})
}

// One extra unit costs between 0 and the highest unit price (no jumps).
func TestPropMarginalCostBounded(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		tiers := genTiers().Draw(t, "tiers")
		q := rapid.Int64Range(0, 1_000_000).Draw(t, "quantity")
		var maxPrice int64
		for _, tr := range tiers {
			if tr.UnitPrice > maxPrice {
				maxPrice = tr.UnitPrice
			}
		}
		a, b := mustRate(t, tiers, q), mustRate(t, tiers, q+1)
		if d := b.AmountMicro - a.AmountMicro; d < 0 || d > maxPrice {
			t.Fatalf("marginal cost %d outside [0, %d]", d, maxPrice)
		}
	})
}

// Rounding to minor units is off by at most half a unit, and it happens once.
func TestPropRoundingError(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		tiers := genTiers().Draw(t, "tiers")
		q := rapid.Int64Range(0, 1_000_000).Draw(t, "quantity")
		r := mustRate(t, tiers, q)
		diff := r.Amount*microPerUnit - r.AmountMicro
		if diff < -microPerUnit/2 || diff > microPerUnit/2 {
			t.Fatalf("rounding error %d micro-units", diff)
		}
	})
}

// Usage inside a free first tier is always free.
func TestPropFreeAllowance(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		tiers := genTiers().Draw(t, "tiers")
		if len(tiers) < 2 {
			return
		}
		tiers[0].UnitPrice = 0
		q := rapid.Int64Range(0, *tiers[0].UpTo).Draw(t, "quantity")
		if r := mustRate(t, tiers, q); r.AmountMicro != 0 {
			t.Fatalf("usage %d inside the free tier cost %d", q, r.AmountMicro)
		}
	})
}

// Invoice total equals the sum of its lines, and the result does not depend
// on the order of the prices in the plan.
func TestPropInvoice(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 4).Draw(t, "meters")
		plan := PricePlan{Currency: "USD", BaseFee: rapid.Int64Range(0, 100_000).Draw(t, "base fee")}
		usage := map[string]int64{}
		for i := 0; i < n; i++ {
			name := fmt.Sprintf("meter_%d", i)
			plan.Prices = append(plan.Prices, MeterPrice{Meter: name, Tiers: genTiers().Draw(t, "tiers "+name)})
			usage[name] = rapid.Int64Range(0, 100_000).Draw(t, "usage "+name)
		}

		inv, err := ratePlan(plan, usage)
		if err != nil {
			t.Fatal(err)
		}
		var sum int64
		for _, l := range inv.Lines {
			sum += l.Amount
		}
		if sum != inv.Total {
			t.Fatalf("lines add up to %d, total is %d", sum, inv.Total)
		}

		reversed := plan
		reversed.Prices = nil
		for i := len(plan.Prices) - 1; i >= 0; i-- {
			reversed.Prices = append(reversed.Prices, plan.Prices[i])
		}
		inv2, err := ratePlan(reversed, usage)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(inv, inv2) {
			t.Fatalf("result depends on price order:\n%+v\n%+v", inv, inv2)
		}
	})
}
