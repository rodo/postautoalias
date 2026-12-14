package ratelimit

import "testing"

func TestCheck(t *testing.T) {
	policy := Policy{
		PerSender: Limits{Hour: 3, Day: 10, Year: 300, Total: 500},
		Global:    Limits{Hour: 10, Day: 50, Year: 2000, Total: 5000},
	}

	cases := []struct {
		name       string
		usage      Usage
		wantAllow  bool
		wantScope  string
		wantWindow string
	}{
		{
			name:      "well under all limits",
			usage:     Usage{PerSender: Counts{1, 2, 10, 20}, Global: Counts{2, 5, 50, 100}},
			wantAllow: true,
		},
		{
			name:       "per-sender hour reached",
			usage:      Usage{PerSender: Counts{Hour: 3}, Global: Counts{Hour: 3}},
			wantAllow:  false,
			wantScope:  "per_sender",
			wantWindow: "hour",
		},
		{
			name:       "per-sender total reached",
			usage:      Usage{PerSender: Counts{Hour: 0, Day: 0, Year: 0, Total: 500}},
			wantAllow:  false,
			wantScope:  "per_sender",
			wantWindow: "total",
		},
		{
			name:       "global day backstop reached",
			usage:      Usage{PerSender: Counts{Hour: 1}, Global: Counts{Day: 50}},
			wantAllow:  false,
			wantScope:  "global",
			wantWindow: "day",
		},
		{
			name:      "just below per-sender hour",
			usage:     Usage{PerSender: Counts{Hour: 2}, Global: Counts{Hour: 2}},
			wantAllow: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := Check(tc.usage, policy)
			if d.Allowed != tc.wantAllow {
				t.Fatalf("Allowed = %v, want %v", d.Allowed, tc.wantAllow)
			}
			if !tc.wantAllow {
				if d.Scope != tc.wantScope || d.Window != tc.wantWindow {
					t.Errorf("got scope/window %q/%q, want %q/%q", d.Scope, d.Window, tc.wantScope, tc.wantWindow)
				}
			}
		})
	}
}

func TestLimitsActive(t *testing.T) {
	cases := map[string]struct {
		l    Limits
		want bool
	}{
		"empty":       {Limits{}, false},
		"zero fields": {Limits{0, 0, 0, 0}, false},
		"negative":    {Limits{Hour: -1}, false},
		"hour set":    {Limits{Hour: 1}, true},
		"total set":   {Limits{Total: 5000}, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := tc.l.Active(); got != tc.want {
				t.Errorf("Active() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCheckZeroLimitMeansUnlimited(t *testing.T) {
	// All per-sender limits disabled; a huge count must still be allowed.
	policy := Policy{PerSender: Limits{}, Global: Limits{}}
	d := Check(Usage{PerSender: Counts{1_000_000, 1_000_000, 1_000_000, 1_000_000}}, policy)
	if !d.Allowed {
		t.Errorf("zero limits should mean unlimited, got denied: %+v", d)
	}
}
