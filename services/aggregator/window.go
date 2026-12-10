package main

import "time"

// bucketStart returns the beginning of the hourly window (UTC) to which an event belongs,
// based on the time it occurred (event_time), rather than the time it arrived.
func bucketStart(eventTime time.Time) time.Time {
	return eventTime.UTC().Truncate(time.Hour)
}
