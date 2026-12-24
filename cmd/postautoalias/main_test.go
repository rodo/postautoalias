package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rodo/postautoalias/internal/exitcode"
)

func writeConfig(t *testing.T, dsn string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.json")
	body := `{"database":{"dsn":"` + dsn + `"},"mail":{"bot_from":"bot@exemple.com"},"managed_domains":["exemple.com"]}`
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func runCheck(t *testing.T, path string) (int, string, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out, errOut bytes.Buffer
	code := check(ctx, path, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestCheckMissingConfig(t *testing.T) {
	code, out, errOut := runCheck(t, filepath.Join(t.TempDir(), "absent.json"))
	if code != exitcode.Config {
		t.Fatalf("code = %d, want %d", code, exitcode.Config)
	}
	if out != "" || !strings.Contains(errOut, "no such file") {
		t.Fatalf("out=%q errOut=%q", out, errOut)
	}
}

func TestCheckMalformedDSN(t *testing.T) {
	code, _, errOut := runCheck(t, writeConfig(t, "postgres://%zz"))
	if code != exitcode.Config {
		t.Fatalf("code = %d, want %d (stderr %q)", code, exitcode.Config, errOut)
	}
}

func TestCheckUnreachableDatabase(t *testing.T) {
	// Port 1 on loopback: connection refused immediately.
	code, out, errOut := runCheck(t, writeConfig(t, "postgres://u:secret@127.0.0.1:1/db?connect_timeout=2"))
	if code != exitcode.Unavailable {
		t.Fatalf("code = %d, want %d (stderr %q)", code, exitcode.Unavailable, errOut)
	}
	if !strings.Contains(out, "config: OK") {
		t.Fatalf("out = %q, want config OK line", out)
	}
	if strings.Contains(out+errOut, "secret") {
		t.Fatalf("password leaked: out=%q errOut=%q", out, errOut)
	}
}

func TestParseFlagsConfig(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantPath string
		wantRest []string
		wantErr  bool
	}{
		{"none", []string{"nh", "s", "r", "d", "u"}, "", []string{"nh", "s", "r", "d", "u"}, false},
		{"empty", nil, "", nil, false},
		{"separate", []string{"--config", "/x.json", "--check"}, "/x.json", []string{"--check"}, false},
		{"equals", []string{"--config=/x.json", "nh", "s"}, "/x.json", []string{"nh", "s"}, false},
		{"single dash", []string{"-config", "/x.json"}, "/x.json", []string{}, false},
		{"single dash equals", []string{"-config=/x.json"}, "/x.json", []string{}, false},
		{"missing value", []string{"--config"}, "", nil, true},
		{"empty value", []string{"--config="}, "", nil, true},
		{"empty separate value", []string{"--config", ""}, "", nil, true},
		{"not leading", []string{"nh", "--config", "/x.json"}, "", []string{"nh", "--config", "/x.json"}, false},
		{"prefix only", []string{"--configx"}, "", []string{"--configx"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts, rest, err := parseFlags(tt.args)
			path := opts.configPath
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if path != tt.wantPath {
				t.Fatalf("path = %q, want %q", path, tt.wantPath)
			}
			if strings.Join(rest, "|") != strings.Join(tt.wantRest, "|") || len(rest) != len(tt.wantRest) {
				t.Fatalf("rest = %q, want %q", rest, tt.wantRest)
			}
		})
	}
}

func TestConfigPathPrecedence(t *testing.T) {
	t.Setenv("POSTAUTOALIAS_CONFIG", "/env.json")
	if got := configPath("/flag.json"); got != "/flag.json" {
		t.Fatalf("flag should win, got %q", got)
	}
	if got := configPath(""); got != "/env.json" {
		t.Fatalf("env should apply, got %q", got)
	}
	t.Setenv("POSTAUTOALIAS_CONFIG", "")
	if got := configPath(""); got != defaultConfigPath {
		t.Fatalf("default expected, got %q", got)
	}
}

func TestCheckWordModeReportsWordlist(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	body := `{"database":{"dsn":"postgres://u@127.0.0.1:1/db?connect_timeout=2"},"alias":{"mode":"word"},` +
		`"mail":{"bot_from":"bot@exemple.com"},"managed_domains":["exemple.com"]}`
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	_, out, _ := runCheck(t, p)
	if !strings.Contains(out, "wordlist: OK (") {
		t.Fatalf("out = %q, want a wordlist OK line", out)
	}
}

func TestParseFlagsVerbose(t *testing.T) {
	tests := []struct {
		args        []string
		wantVerbose bool
		wantPath    string
		wantRest    []string
	}{
		{[]string{"--verbose", "nh", "s"}, true, "", []string{"nh", "s"}},
		{[]string{"-verbose"}, true, "", []string{}},
		{[]string{"--verbose", "--config", "/x.json", "nh"}, true, "/x.json", []string{"nh"}},
		{[]string{"--config=/x.json", "--verbose", "--check"}, true, "/x.json", []string{"--check"}},
		{[]string{"nh", "--verbose"}, false, "", []string{"nh", "--verbose"}},
	}
	for _, tt := range tests {
		opts, rest, err := parseFlags(tt.args)
		if err != nil {
			t.Fatalf("parseFlags(%q): %v", tt.args, err)
		}
		if opts.verbose != tt.wantVerbose || opts.configPath != tt.wantPath ||
			strings.Join(rest, "|") != strings.Join(tt.wantRest, "|") {
			t.Errorf("parseFlags(%q) = %+v %q, want verbose=%v path=%q rest=%q",
				tt.args, opts, rest, tt.wantVerbose, tt.wantPath, tt.wantRest)
		}
	}
}

func runPurge(t *testing.T, path string) (int, string, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out, errOut bytes.Buffer
	code := purgeAudit(ctx, path, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestPurgeAuditMissingConfig(t *testing.T) {
	code, out, _ := runPurge(t, filepath.Join(t.TempDir(), "absent.json"))
	if code != exitcode.Config || out != "" {
		t.Fatalf("code = %d out = %q, want %d and no output", code, out, exitcode.Config)
	}
}

func TestPurgeAuditUnreachableDatabase(t *testing.T) {
	code, out, errOut := runPurge(t, writeConfig(t, "postgres://u:secret@127.0.0.1:1/db?connect_timeout=2"))
	if code != exitcode.Unavailable {
		t.Fatalf("code = %d, want %d (stderr %q)", code, exitcode.Unavailable, errOut)
	}
	if strings.Contains(out+errOut, "secret") {
		t.Fatalf("password leaked: out=%q errOut=%q", out, errOut)
	}
}
