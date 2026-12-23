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
