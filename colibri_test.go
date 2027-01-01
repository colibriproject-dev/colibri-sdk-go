package colibri

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestInitializeAppInvalidConfig(t *testing.T) {
	// Use a fresh process for each case so the logger starts uninitialized.
	if os.Getenv("COLIBRI_TEST_STARTUP") == "1" {
		InitializeApp()
		return
	}

	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		env  []string
		want string
	}{
		{
			name: "missing app name",
			env:  []string{"ENVIRONMENT=development"},
			want: `error="app name is not configured"`,
		},
		{
			name: "invalid port",
			env:  []string{"ENVIRONMENT=sandbox", "APP_NAME=example", "APP_TYPE=service", "CLOUD=none", "PORT=abc"},
			want: `"error":"could not parse PORT`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), binary, "-test.run=^TestInitializeAppInvalidConfig$")
			cmd.Dir = t.TempDir() // Keep config.Load from reading a local .env file.
			cmd.Env = append(tc.env, "COLIBRI_TEST_STARTUP=1")
			out, err := cmd.CombinedOutput()
			if _, ok := err.(*exec.ExitError); !ok {
				t.Fatalf("expected startup to fail, got %v\n%s", err, out)
			}
			if !strings.Contains(string(out), tc.want) {
				t.Errorf("expected log containing %q, got:\n%s", tc.want, out)
			}
		})
	}
}
