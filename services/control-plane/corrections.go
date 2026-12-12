package main

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// Corrections look back at most this many finalized periods. Ingestion rejects events
// older than 30 days, so late data can touch only the last two periods; 3 leaves a margin.
const correctionLookback = 3

type billedKey struct {
	periodUnix int64 // start of the billed period (Unix seconds, time-zone independent)
	meter      string
}

// billedVal is everything already billed for a period and meter:
// the original usage line plus all earlier corrections.
type billedVal struct {
	quantity int64
	amount   int64
}

type periodUsage struct {
	start time.Time
	usage map[string]int64 // current usage per meter for that period
}

type correctionLine struct {
	Period      time.Time
	Meter       string
	Quantity    int64 // change in usage since it was billed
	Amount      int64 // change in amount (minor units)
	Description string
}

// addSigned adds two signed integers with overflow detection.
func addSigned(a, b int64) (int64, error) {
	if (b > 0 && a > math.MaxInt64-b) || (b < 0 && a < math.MinInt64-b) {
		return 0, errOverflow
	}
	return a + b, nil
}

// computeCorrections compares what is billed with what the current usage would cost
// and emits one line per (period, meter) whose amount differs. The amount is
// "price of the full current usage" minus "everything billed so far", so rounding
// never accumulates: the sum over time always equals the rounded price of the final usage.
// Pure function, deterministic order (periods ascending, meters alphabetical).
func computeCorrections(plan PricePlan, periods []periodUsage, billed map[billedKey]billedVal) ([]correctionLine, error) {
	ps := append([]periodUsage(nil), periods...)
	sort.Slice(ps, func(i, j int) bool { return ps[i].start.Before(ps[j].start) })
	prices := append([]MeterPrice(nil), plan.Prices...)
	sort.Slice(prices, func(i, j int) bool { return prices[i].Meter < prices[j].Meter })

	var out []correctionLine
	for _, p := range ps {
		for _, mp := range prices {
			newQty := p.usage[mp.Meter]
			b := billed[billedKey{p.start.Unix(), mp.Meter}]

			r, err := rateLine(mp.Tiers, newQty)
			if err != nil {
				return nil, fmt.Errorf("meter %q: %w", mp.Meter, err)
			}
			delta, err := addSigned(r.Amount, -b.amount)
			if err != nil {
				return nil, err
			}
			if delta == 0 {
				continue // nothing to correct (also true for extra usage inside a free tier)
			}
			qty := newQty - b.quantity
			out = append(out, correctionLine{
				Period:      p.start.UTC(),
				Meter:       mp.Meter,
				Quantity:    qty,
				Amount:      delta,
				Description: fmt.Sprintf("Correction %s: %s (%+d units)", p.start.UTC().Format("2006-01"), mp.Meter, qty),
			})
		}
	}
	return out, nil
}
