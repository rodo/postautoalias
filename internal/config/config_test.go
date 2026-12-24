package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func writeTemp(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	return p
}

func TestLoadAppliesDefaults(t *testing.T) {
	p := writeTemp(t, `{
	  "database": {"dsn": "postgres://x"},
	  "mail": {"bot_from": "bot@exemple.com"},
	  "managed_domains": ["exemple.com"]
	}`)
	c, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Alias.Length != 8 {
		t.Errorf("default length = %d, want 8", c.Alias.Length)
	}
	if c.Alias.MaxAttempts != 5 {
		t.Errorf("default max_attempts = %d, want 5", c.Alias.MaxAttempts)
	}
	if c.Alias.Charset != defaultCharset {
		t.Errorf("default charset = %q, want %q", c.Alias.Charset, defaultCharset)
	}
	if c.Alias.Mode != ModeRandom {
		t.Errorf("default mode = %q, want %q", c.Alias.Mode, ModeRandom)
	}
}

func TestLoadAliasMode(t *testing.T) {
	base := `{"database": {"dsn": "d"}, "mail": {"bot_from": "b@x"}, "managed_domains": ["x"], "alias": {"mode": %q}}`
	c, err := Load(writeTemp(t, fmt.Sprintf(base, ModeWord)))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Alias.Mode != ModeWord {
		t.Errorf("mode = %q, want %q", c.Alias.Mode, ModeWord)
	}
	if _, err := Load(writeTemp(t, fmt.Sprintf(base, "fancy"))); err == nil {
		t.Error("expected error for unknown alias.mode")
	}
}

func TestLoadParsesRateLimits(t *testing.T) {
	p := writeTemp(t, `{
	  "database": {"dsn": "postgres://x"},
	  "mail": {"bot_from": "bot@exemple.com"},
	  "managed_domains": ["exemple.com"],
	  "rate_limits": {
	    "per_sender": {"hour": 3, "day": 10, "year": 300, "total": 500},
	    "global": {"hour": 10, "day": 50, "year": 2000, "total": 5000}
	  }
	}`)
	c, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.RateLimits.PerSender.Hour != 3 || c.RateLimits.PerSender.Total != 500 {
		t.Errorf("per_sender = %+v", c.RateLimits.PerSender)
	}
	if c.RateLimits.Global.Day != 50 || c.RateLimits.Global.Total != 5000 {
		t.Errorf("global = %+v", c.RateLimits.Global)
	}
}

func TestLoadDefaultsRateLimitsWhenOmitted(t *testing.T) {
	// A config without a rate_limits block must not run unlimited: the
	// documented defaults are applied so the anti-abuse limits stay on.
	p := writeTemp(t, `{
	  "database": {"dsn": "postgres://x"},
	  "mail": {"bot_from": "bot@exemple.com"},
	  "managed_domains": ["exemple.com"]
	}`)
	c, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.RateLimits.PerSender != defaultPerSenderLimits {
		t.Errorf("per_sender = %+v, want %+v", c.RateLimits.PerSender, defaultPerSenderLimits)
	}
	if c.RateLimits.Global != defaultGlobalLimits {
		t.Errorf("global = %+v, want %+v", c.RateLimits.Global, defaultGlobalLimits)
	}
}

func TestLoadKeepsPartialRateLimits(t *testing.T) {
	// A scope with at least one window set is a deliberate choice and must be
	// left untouched (no defaults merged in).
	p := writeTemp(t, `{
	  "database": {"dsn": "postgres://x"},
	  "mail": {"bot_from": "bot@exemple.com"},
	  "managed_domains": ["exemple.com"],
	  "rate_limits": {"per_sender": {"hour": 1}}
	}`)
	c, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.RateLimits.PerSender.Hour != 1 || c.RateLimits.PerSender.Day != 0 {
		t.Errorf("per_sender = %+v, want only hour=1", c.RateLimits.PerSender)
	}
	// The omitted global scope still gets its defaults.
	if c.RateLimits.Global != defaultGlobalLimits {
		t.Errorf("global = %+v, want %+v", c.RateLimits.Global, defaultGlobalLimits)
	}
}

func TestValidateRejectsMissingFields(t *testing.T) {
	cases := map[string]string{
		"no dsn":     `{"mail": {"bot_from": "b@x"}, "managed_domains": ["x"]}`,
		"no botfrom": `{"database": {"dsn": "d"}, "managed_domains": ["x"]}`,
		"no domains": `{"database": {"dsn": "d"}, "mail": {"bot_from": "b@x"}}`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(writeTemp(t, content)); err == nil {
				t.Error("expected validation error, got nil")
			}
		})
	}
}

func TestManagesDomain(t *testing.T) {
	c := &Config{ManagedDomains: []string{"Exemple.com", " autre.fr "}}
	cases := map[string]bool{
		"exemple.com": true,
		"EXEMPLE.COM": true,
		"autre.fr":    true,
		"inconnu.com": false,
		"":            false,
	}
	for domain, want := range cases {
		if got := c.ManagesDomain(domain); got != want {
			t.Errorf("ManagesDomain(%q) = %v, want %v", domain, got, want)
		}
	}
}

func TestLoadAuditDefaults(t *testing.T) {
	c, err := Load(writeTemp(t, `{"database": {"dsn": "d"}, "mail": {"bot_from": "b@x"}, "managed_domains": ["x"]}`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Audit.MaxUnauthenticatedPerHour != DefaultMaxUnauthenticatedPerHour {
		t.Errorf("max_unauthenticated_per_hour = %d, want %d", c.Audit.MaxUnauthenticatedPerHour, DefaultMaxUnauthenticatedPerHour)
	}
	if c.Audit.RetentionDays != DefaultRetentionDays {
		t.Errorf("retention_days = %d, want %d", c.Audit.RetentionDays, DefaultRetentionDays)
	}
	if c.Audit.UnauthenticatedRetentionDays != DefaultUnauthenticatedRetentionDays {
		t.Errorf("unauthenticated_retention_days = %d, want %d", c.Audit.UnauthenticatedRetentionDays, DefaultUnauthenticatedRetentionDays)
	}
}

func TestLoadAuditExplicit(t *testing.T) {
	c, err := Load(writeTemp(t, `{"database": {"dsn": "d"}, "mail": {"bot_from": "b@x"}, "managed_domains": ["x"],
	  "audit": {"max_unauthenticated_per_hour": -1, "retention_days": 90, "unauthenticated_retention_days": -1}}`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Audit.MaxUnauthenticatedPerHour != -1 || c.Audit.RetentionDays != 90 || c.Audit.UnauthenticatedRetentionDays != -1 {
		t.Errorf("audit = %+v, want {-1 90 -1}", c.Audit)
	}
}
