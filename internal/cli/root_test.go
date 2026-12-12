package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := NewRootCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestVersion(t *testing.T) {
	out, err := run(t, "version")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "telesift ") {
		t.Errorf("version output = %q, want it to start with %q", out, "telesift ")
	}
}

func TestPlannedCommandsReturnNotImplemented(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, name := range []string{"scan", "recommend"} {
		if _, err := run(t, name); !errors.Is(err, errNotImplemented) {
			t.Errorf("%s: err = %v, want errNotImplemented", name, err)
		}
	}
}

func TestScanRejectsBadConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "telesift.yaml")
	if err := os.WriteFile(path, []byte("prometheus:\n  url: http://prometheus:9090\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := run(t, "scan", "--config", path, "--prometheus-url", "ftp://nope")
	if err == nil || !strings.Contains(err.Error(), "prometheus.url") {
		t.Fatalf("scan config: %v", err)
	}
}
