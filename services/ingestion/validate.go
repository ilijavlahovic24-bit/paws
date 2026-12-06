package main

import (
	"fmt"
	"regexp"
	"time"
)

type UsageEvent struct {
	EventID    string            `json:"event_id"`
	Meter      string            `json:"meter"`
	Quantity   int64             `json:"quantity"`
	EventTime  time.Time         `json:"event_time"`
	Properties map[string]string `json:"properties,omitempty"`
}

type validator struct {
	maxFuture time.Duration
	maxAge    time.Duration
	now       func() time.Time
}

func newValidator() *validator {
	return &validator{
		maxFuture: 5 * time.Minute,
		maxAge:    30 * 24 * time.Hour,
		now:       time.Now,
	}
}

var meterRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// validate vraća razlog odbijanja ili prazan string ako je događaj ispravan.
func (v *validator) validate(e UsageEvent) string {
	switch {
	case e.EventID == "":
		return "event_id je obavezan"
	case len(e.EventID) > 128:
		return "event_id je duži od 128 karaktera"
	case !meterRe.MatchString(e.Meter):
		return "meter nije ispravan"
	case e.Quantity <= 0:
		return "quantity mora biti > 0"
	case e.EventTime.IsZero():
		return "event_time je obavezan"
	}
	now := v.now()
	if e.EventTime.After(now.Add(v.maxFuture)) {
		return fmt.Sprintf("event_time je više od %s u budućnosti", v.maxFuture)
	}
	if e.EventTime.Before(now.Add(-v.maxAge)) {
		return fmt.Sprintf("event_time je stariji od %s", v.maxAge)
	}
	return ""
}
