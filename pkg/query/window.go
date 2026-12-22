package query

import (
	"fmt"
	"regexp"
	"time"
)

var (
	windowDuration   = regexp.MustCompile(`^\d+[mhdw]( offset \d+[mhdw])?$`)
	windowTimestamps = regexp.MustCompile(`^\d+[,|-]\d+$`)
	windowRFC3339    = regexp.MustCompile(`^([^,]+),([^,]+)$`)
)

// ValidateWindow reports whether a window string is one the Kubecost APIs
// accept, so that mistakes get a clear error before any query is made.
func ValidateWindow(window string) error {
	switch window {
	case "today", "yesterday", "week", "lastweek", "month", "lastmonth":
		return nil
	}
	if windowDuration.MatchString(window) || windowTimestamps.MatchString(window) {
		return nil
	}
	if m := windowRFC3339.FindStringSubmatch(window); m != nil {
		_, startErr := time.Parse(time.RFC3339, m[1])
		_, endErr := time.Parse(time.RFC3339, m[2])
		if startErr == nil && endErr == nil {
			return nil
		}
	}
	return fmt.Errorf("illegal window: %q; use e.g. '7d', '24h', '7d offset 48h', 'today', 'lastweek', or '2026-01-01T00:00:00Z,2026-01-02T00:00:00Z'", window)
}
