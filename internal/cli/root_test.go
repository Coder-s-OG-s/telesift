package cli

import (
	"bytes"
	"errors"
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
	for _, name := range []string{"scan", "recommend"} {
		if _, err := run(t, name); !errors.Is(err, errNotImplemented) {
			t.Errorf("%s: err = %v, want errNotImplemented", name, err)
		}
	}
}
