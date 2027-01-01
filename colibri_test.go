package colibri

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// envRunApp makes the test binary behave as an application, see TestMain.
const envRunApp = "COLIBRI_TEST_RUN_APP"

// TestMain also runs an application in the processes started by runApp, because an invalid
// configuration ends the process, and the logger is created only once in each one.
func TestMain(m *testing.M) {
	if os.Getenv(envRunApp) != "" {
		InitializeApp()
		logging.Debug(context.Background()).Msg("application started")
		os.Exit(0)
	}

	os.Exit(m.Run())
}

// runApp runs an application in another process, with only the given variables and .env file. It
// returns what the application wrote and the error of its exit code.
func runApp(t *testing.T, dotEnv string, env ...string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"), []byte(dotEnv), 0o600))

	cmd := exec.CommandContext(t.Context(), os.Args[0])
	cmd.Dir = dir
	cmd.Env = append(env, envRunApp+"=1")
	output, err := cmd.CombinedOutput()

	return string(output), err
}

func TestInitializeAppWithInvalidConfig(t *testing.T) {
	valid := []string{"ENVIRONMENT=production", "APP_NAME=app", "APP_TYPE=service", "CLOUD=none"}

	for name, test := range map[string]struct {
		env      []string
		expected []string
	}{
		"missing ENVIRONMENT":   {valid[1:], []string{"environment is not configured"}},
		"missing APP_NAME":      {valid[:1], []string{"app name is not configured"}},
		"invalid PORT":          {append(valid[:4:4], "PORT=abc"), []string{"PORT", "abc"}},
		"invalid cache timeout": {append(valid[:4:4], "CACHE_TIMEOUT_MS=abc"), []string{"CACHE_TIMEOUT_MS", "abc"}},
		"zero cache timeout":    {append(valid[:4:4], "CACHE_TIMEOUT_MS=0"), []string{"CACHE_TIMEOUT_MS", "greater than zero"}},
	} {
		t.Run("Should end and log the error with "+name, func(t *testing.T) {
			output, err := runApp(t, "", test.env...)

			_, ok := errors.AsType[*exec.ExitError](err)
			assert.True(t, ok, "the application must end with an error, got %v", err)
			assert.Contains(t, output, `"level":"ERROR"`)
			assert.NotContains(t, output, "nil pointer")
			assert.NotContains(t, output, "application started")
			for _, text := range test.expected {
				assert.Contains(t, output, text)
			}
		})
	}
}

func TestInitializeAppWithValidConfig(t *testing.T) {
	const dotEnv = "APP_NAME=app\nAPP_TYPE=service\nCLOUD=none\nLOG_LEVEL=debug\n"

	// the debug message also shows that LOG_LEVEL is read from the .env file
	for environment, expected := range map[string]string{
		"development": `level=DEBUG msg="application started"`,
		"production":  `"level":"DEBUG","msg":"application started"`,
	} {
		t.Run("Should keep the log format and level in "+environment, func(t *testing.T) {
			output, err := runApp(t, dotEnv, "ENVIRONMENT="+environment)

			assert.NoError(t, err)
			assert.Contains(t, output, expected)
		})
	}

	t.Run("Should initialize in this process", func(t *testing.T) {
		t.Setenv("ENVIRONMENT", "test")
		t.Setenv("APP_NAME", "app")
		t.Setenv("APP_TYPE", "service")
		t.Setenv("CLOUD", "none")

		assert.NotPanics(t, InitializeApp)
	})
}
