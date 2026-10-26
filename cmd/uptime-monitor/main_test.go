package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLI_Version(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"version"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "commit") {
		t.Fatalf("unexpected version output: %q", out.String())
	}
}

func TestCLI_Validate(t *testing.T) {
	var out, errBuf bytes.Buffer
	cfgPath := filepath.Join("..", "..", "configs", "config.yaml")
	code := run([]string{"validate", "-config", cfgPath}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "configuration valid") {
		t.Fatalf("unexpected stdout: %q", out.String())
	}

	badPath := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(badPath, []byte("storage:\n  driver: invalid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	code = run([]string{"validate", "-config", badPath}, &out, &errBuf)
	if code == 0 {
		t.Fatal("expected non-zero exit code for invalid config")
	}
	if !strings.Contains(errBuf.String(), "storage.driver") {
		t.Fatalf("expected validation detail in stderr, got: %q", errBuf.String())
	}
}

func TestCLI_Migrate(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	cfgPath := filepath.Join(t.TempDir(), "cfg.yaml")
	content := "storage:\n  driver: sqlite\n  dsn: file:" + filepath.ToSlash(dbPath) + "\nmonitors: []\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	code := run([]string{"migrate", "-config", cfgPath}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("migrate exit code = %d, stderr = %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "migrations applied") {
		t.Fatalf("unexpected migrate stdout: %q", out.String())
	}
}

func TestCLI_UnknownCommand(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"bogus"}, &out, &errBuf)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
}
