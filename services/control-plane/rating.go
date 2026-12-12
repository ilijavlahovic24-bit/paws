package main

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

// Prices are stored as integers scaled by 1e-6 of the minor currency unit
// (e.g. 500_000 = 0.5 cent per usage unit). Rounding to whole minor units
// (cents) happens exactly once, at the invoice-line level.
const microPerUnit int64 = 1_000_000

var (
	errOverflow         = errors.New("arithmetic overflow")
	errInvalidTiers     = errors.New("invalid tiers")
	errNegativeQuantity = errors.New("negative quantity")
	errInvalidPlan      = errors.New("invalid plan")
)

// Tier is one step of graduated pricing. UpTo is the CUMULATIVE upper bound
// (inclusive); nil means open-ended and is only allowed on the last tier.
// A free allowance is simply a first tier with UnitPrice 0.
type Tier struct {
	UpTo      *int64 `json:"up_to"`
	UnitPrice int64  `json:"unit_price"`
}

// TierLine is the breakdown of how much usage fell into one tier.
type TierLine struct {
	Tier        int   `json:"tier"`
	Quantity    int64 `json:"quantity"`
	UnitPrice   int64 `json:"unit_price"`
	AmountMicro int64 `json:"amount_micro"`
}

type RatedLine struct {
	Quantity    int64
	Tiers       []TierLine
	AmountMicro int64 // exact amount, before rounding
	Amount      int64 // rounded to minor units, once
}

type MeterPrice struct {
	Meter string
	Tiers []Tier
}

type PricePlan struct {
	Currency string
	BaseFee  int64 // minor units, >= 0
	Prices   []MeterPrice
}

type InvoiceLine struct {
	Description string
	Meter       string // empty for the base fee
	Quantity    int64
	Amount      int64 // minor units
	Tiers       []TierLine
}

type RatedInvoice struct {
	Currency string
	Lines    []InvoiceLine
	Total    int64
}

// validateTiers checks that tiers are strictly increasing, continuous
// (guaranteed by cumulative bounds), non-negative in price, and that only
// the last tier is open-ended.
func validateTiers(tiers []Tier) error {
	if len(tiers) == 0 {
		return fmt.Errorf("%w: at least one tier is required", errInvalidTiers)
	}
	var prev int64
	for i, t := range tiers {
		if t.UnitPrice < 0 {
			return fmt.Errorf("%w: tier %d has a negative price", errInvalidTiers, i)
		}
		last := i == len(tiers)-1
		switch {
		case last && t.UpTo != nil:
			return fmt.Errorf("%w: the last tier must be open-ended (up_to = null)", errInvalidTiers)
		case !last && t.UpTo == nil:
			return fmt.Errorf("%w: only the last tier may be open-ended", errInvalidTiers)
		case !last && *t.UpTo <= prev:
			return fmt.Errorf("%w: up_to must be positive and strictly increasing (tier %d)", errInvalidTiers, i)
		}
		if !last {
			prev = *t.UpTo
		}
	}
	return nil
}

// Overflow-checked arithmetic (all operands are non-negative here).
func mulCheck(a, b int64) (int64, error) {
	if b != 0 && a > math.MaxInt64/b {
		return 0, errOverflow
	}
	return a * b, nil
}

func addCheck(a, b int64) (int64, error) {
	if a > math.MaxInt64-b {
		return 0, errOverflow
	}
	return a + b, nil
}

// roundMicro converts scaled micro-units to minor units, rounding half up.
func roundMicro(v int64) (int64, error) {
	s, err := addCheck(v, microPerUnit/2)
	if err != nil {
		return 0, err
	}
	return s / microPerUnit, nil
}

// rateLine prices a quantity with graduated tiers. Pure function: no I/O, no clock.
func rateLine(tiers []Tier, quantity int64) (RatedLine, error) {
	var res RatedLine
	if quantity < 0 {
		return res, errNegativeQuantity
	}
	if err := validateTiers(tiers); err != nil {
		return res, err
	}

	var lower, total int64
	for i, t := range tiers {
		if quantity <= lower {
			break
		}
		upper := quantity
		if t.UpTo != nil && *t.UpTo < quantity {
			upper = *t.UpTo
		}
		inTier := upper - lower

		amt, err := mulCheck(inTier, t.UnitPrice)
		if err != nil {
			return res, err
		}
		if total, err = addCheck(total, amt); err != nil {
			return res, err
		}
		res.Tiers = append(res.Tiers, TierLine{Tier: i, Quantity: inTier, UnitPrice: t.UnitPrice, AmountMicro: amt})

		if t.UpTo != nil {
			lower = *t.UpTo
		}
	}

	res.Quantity = quantity
	res.AmountMicro = total
	var err error
	if res.Amount, err = roundMicro(total); err != nil {
		return res, err
	}
	return res, nil
}

// ratePlan produces the invoice lines for one billing period from the usage
// per meter. Output order is deterministic (base fee first, then meters sorted
// by name), independent of the order of plan.Prices. Usage of meters that are
// not in the plan is ignored: it cannot be priced.
func ratePlan(plan PricePlan, usage map[string]int64) (RatedInvoice, error) {
	inv := RatedInvoice{Currency: plan.Currency}
	if plan.BaseFee < 0 {
		return inv, fmt.Errorf("%w: negative base fee", errInvalidPlan)
	}

	prices := append([]MeterPrice(nil), plan.Prices...)
	sort.Slice(prices, func(i, j int) bool { return prices[i].Meter < prices[j].Meter })
	for i := 1; i < len(prices); i++ {
		if prices[i].Meter == prices[i-1].Meter {
			return inv, fmt.Errorf("%w: duplicate meter %q", errInvalidPlan, prices[i].Meter)
		}
	}

	var total int64
	if plan.BaseFee > 0 {
		inv.Lines = append(inv.Lines, InvoiceLine{Description: "Base fee", Quantity: 1, Amount: plan.BaseFee})
		total = plan.BaseFee
	}
	for _, p := range prices {
		r, err := rateLine(p.Tiers, usage[p.Meter])
		if err != nil {
			return inv, fmt.Errorf("meter %q: %w", p.Meter, err)
		}
		if total, err = addCheck(total, r.Amount); err != nil {
			return inv, err
		}
		inv.Lines = append(inv.Lines, InvoiceLine{
			Description: "Usage: " + p.Meter,
			Meter:       p.Meter,
			Quantity:    r.Quantity,
			Amount:      r.Amount,
			Tiers:       r.Tiers,
		})
	}
	inv.Total = total
	return inv, nil
}
