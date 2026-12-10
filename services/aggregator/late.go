package main

import "time"

// defaultAllowedLateness is how late the event is allowed to be and still be considered "on time".
const defaultAllowedLateness = 24 * time.Hour

// isLate returns true if the event arrived later than allowed.
// Late events are still written and aggregated, just flagged (late = true)
// and record in usage.late_events, so billing (Phase 4) decides on the correction.
func isLate(eventTime, now time.Time, allowedLateness time.Duration) bool {
	return eventTime.Before(now.Add(-allowedLateness))
}
