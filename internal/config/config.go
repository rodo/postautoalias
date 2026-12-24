// Package config loads and validates the bot configuration.
// JSON (stdlib) is used on purpose to keep the only external dependency the
// PostgreSQL driver.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/rodo/postautoalias/internal/ratelimit"
)

const defaultCharset = "abcdefghijklmnopqrstuvwxyz0123456789"

// Alias generation modes (alias.mode).
const (
	// ModeRandom builds an opaque local-part from alias.charset (default).
	ModeRandom = "random"
	// ModeWord builds a readable local-part from the sender's login and the
	// embedded word list, e.g. jean-pomme-radis or jean-pomme-42; it falls
	// back to ModeRandom after alias.max_attempts collisions.
	ModeWord = "word"
)

// Default anti-abuse limits applied when a rate-limit scope is omitted. They
// match the documented defaults (INSTALLATION.md §5). Leaving the section out
// must not silently disable the limits; to intentionally run a scope unlimited,
// set each of its windows to a negative value.
var (
	defaultPerSenderLimits = ratelimit.Limits{Hour: 3, Day: 10, Year: 300, Total: 500}
	defaultGlobalLimits    = ratelimit.Limits{Hour: 10, Day: 50, Year: 2000, Total: 5000}
)

// Default audit_log bounds (audit section). 0 means "use the default"; a
// negative value disables the bound (unlimited rows / keep forever).
const (
	// DefaultMaxUnauthenticatedPerHour caps the audit_log rows written for
	// unauthenticated attempts in any rolling hour (CWE-770). Past it, one
	// marker row is written and the rest go to the mail log only.
	DefaultMaxUnauthenticatedPerHour = 1000
	// DefaultRetentionDays is how long --purge-audit keeps audit rows.
	DefaultRetentionDays = 365
	// DefaultUnauthenticatedRetentionDays is how long --purge-audit keeps the
	// rows of unauthenticated attempts (forgeable From, low audit value).
	DefaultUnauthenticatedRetentionDays = 30
)

// Config is the full bot configuration.
type Config struct {
	Database struct {
		DSN string `json:"dsn"`
	} `json:"database"`
	Alias struct {
		Mode        string `json:"mode"`
		Length      int    `json:"length"`
		Charset     string `json:"charset"`
		MaxAttempts int    `json:"max_attempts"`
	} `json:"alias"`
	Mail struct {
		BotFrom             string `json:"bot_from"`
		ConfirmationSubject string `json:"confirmation_subject"`
	} `json:"mail"`
	ManagedDomains     []string `json:"managed_domains"`
	NotifyUnauthorized bool     `json:"notify_unauthorized"`
	NotifyRateLimited  bool     `json:"notify_rate_limited"`
	RateLimits         struct {
		PerSender ratelimit.Limits `json:"per_sender"`
		Global    ratelimit.Limits `json:"global"`
	} `json:"rate_limits"`
	Audit struct {
		// MaxUnauthenticatedPerHour bounds the audit_log rows of unauthenticated
		// attempts per rolling hour; negative: unlimited.
		MaxUnauthenticatedPerHour int `json:"max_unauthenticated_per_hour"`
		// RetentionDays and UnauthenticatedRetentionDays are applied by
		// --purge-audit; negative: keep forever.
		RetentionDays                int `json:"retention_days"`
		UnauthenticatedRetentionDays int `json:"unauthenticated_retention_days"`
	} `json:"audit"`
}

// Load reads, parses, defaults and validates the config file at path.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", path, err)
	}
	c.applyDefaults()
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *Config) applyDefaults() {
	if c.Alias.Mode == "" {
		c.Alias.Mode = ModeRandom
	}
	if c.Alias.Length == 0 {
		c.Alias.Length = 8
	}
	if c.Alias.Charset == "" {
		c.Alias.Charset = defaultCharset
	}
	if c.Alias.MaxAttempts == 0 {
		c.Alias.MaxAttempts = 5
	}
	if c.Mail.ConfirmationSubject == "" {
		c.Mail.ConfirmationSubject = "Votre nouvel alias : {alias}"
	}
	// An omitted scope is all-zero, which the limiter reads as "unlimited".
	// Fill it with the documented defaults so the anti-abuse limits are on by
	// default. A partially-specified scope is left untouched.
	if c.RateLimits.PerSender == (ratelimit.Limits{}) {
		c.RateLimits.PerSender = defaultPerSenderLimits
	}
	if c.RateLimits.Global == (ratelimit.Limits{}) {
		c.RateLimits.Global = defaultGlobalLimits
	}
	// Same rule for the audit bounds: omitted (0) means the default, so
	// leaving the section out never leaves audit_log unbounded.
	if c.Audit.MaxUnauthenticatedPerHour == 0 {
		c.Audit.MaxUnauthenticatedPerHour = DefaultMaxUnauthenticatedPerHour
	}
	if c.Audit.RetentionDays == 0 {
		c.Audit.RetentionDays = DefaultRetentionDays
	}
	if c.Audit.UnauthenticatedRetentionDays == 0 {
		c.Audit.UnauthenticatedRetentionDays = DefaultUnauthenticatedRetentionDays
	}
}

// Validate checks that the required fields are present and coherent.
func (c *Config) Validate() error {
	switch {
	case c.Database.DSN == "":
		return errors.New("config: database.dsn is required")
	case c.Mail.BotFrom == "":
		return errors.New("config: mail.bot_from is required")
	case len(c.ManagedDomains) == 0:
		return errors.New("config: managed_domains must not be empty")
	case len(c.Alias.Charset) < 2:
		return errors.New("config: alias.charset must contain at least 2 characters")
	case c.Alias.Length <= 0:
		return errors.New("config: alias.length must be > 0")
	case c.Alias.Mode != ModeRandom && c.Alias.Mode != ModeWord:
		return fmt.Errorf("config: alias.mode must be %q or %q, got %q", ModeRandom, ModeWord, c.Alias.Mode)
	}
	return nil
}

// ManagesDomain reports whether domain is served by this instance.
func (c *Config) ManagesDomain(domain string) bool {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" {
		return false
	}
	for _, d := range c.ManagedDomains {
		if strings.ToLower(strings.TrimSpace(d)) == domain {
			return true
		}
	}
	return false
}
