// Package ratelimit contains the pure decision logic for the anti-abuse limits.
// Counting lives in the storage layer; this package only decides allow/deny
// given already-computed counts, which makes it trivial to unit test.
package ratelimit

// Counts holds the number of alias creations observed in each time window.
type Counts struct {
	Hour  int `json:"hour"`
	Day   int `json:"day"`
	Year  int `json:"year"`
	Total int `json:"total"`
}

// Limits is the maximum number of creations allowed per window.
// A value <= 0 means "no limit" for that window.
type Limits struct {
	Hour  int `json:"hour"`
	Day   int `json:"day"`
	Year  int `json:"year"`
	Total int `json:"total"`
}

// Active reports whether at least one window is actually bounded. When no
// window is bounded the limits enforce nothing, so callers can skip the
// machinery that would otherwise be needed to enforce them.
func (l Limits) Active() bool {
	return l.Hour > 0 || l.Day > 0 || l.Year > 0 || l.Total > 0
}

// Usage groups the per-sender and global counts for a single decision.
type Usage struct {
	PerSender Counts
	Global    Counts
}

// Policy groups the per-sender and global limits.
type Policy struct {
	PerSender Limits
	Global    Limits
}

// Decision is the result of Check.
type Decision struct {
	Allowed bool
	Scope   string // "per_sender" | "global" | ""
	Window  string // "hour" | "day" | "year" | "total" | ""
}

// exceeds reports whether the existing counts already reach a limit, meaning a
// new creation must be rejected. A window is checked only when its limit > 0.
func exceeds(c Counts, l Limits) (bool, string) {
	switch {
	case l.Hour > 0 && c.Hour >= l.Hour:
		return true, "hour"
	case l.Day > 0 && c.Day >= l.Day:
		return true, "day"
	case l.Year > 0 && c.Year >= l.Year:
		return true, "year"
	case l.Total > 0 && c.Total >= l.Total:
		return true, "total"
	}
	return false, ""
}

// Check returns whether a new alias creation is allowed. Per-sender limits are
// evaluated first, then the global backstop.
func Check(u Usage, p Policy) Decision {
	if bad, w := exceeds(u.PerSender, p.PerSender); bad {
		return Decision{Allowed: false, Scope: "per_sender", Window: w}
	}
	if bad, w := exceeds(u.Global, p.Global); bad {
		return Decision{Allowed: false, Scope: "global", Window: w}
	}
	return Decision{Allowed: true}
}
