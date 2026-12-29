package config

import (
	"os"
	"path/filepath"
	"testing"

	internalconfig "github.com/leapmux/leapmux/internal/config"
	"github.com/leapmux/leapmux/internal/util/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseDotenv(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		content string
		want    internalconfig.EnvironmentInput
	}{
		"empty file is not the process environment": {"", internalconfig.EnvironmentInput{}},
		"comments and blank lines":                  {"# A=1\n\n  # B=2\nC=3\n", internalconfig.EnvironmentInput{"C=3"}},
		"windows line ends":                         {"A=1\r\nB=2\r\n", internalconfig.EnvironmentInput{"A=1", "B=2"}},
		"byte order mark":                           {"\ufeffA=1\n", internalconfig.EnvironmentInput{"A=1"}},
		"surrounding space":                         {"  A =  1 2  \n", internalconfig.EnvironmentInput{"A=1 2"}},
		"quotes":                                    {"A=\" x \"\nB='y'\nC=\"z\nD=\"\n", internalconfig.EnvironmentInput{"A= x ", "B=y", "C=\"z", "D=\""}},
		"no interpolation":                          {"A=$HOME #x\n", internalconfig.EnvironmentInput{"A=$HOME #x"}},
		"equals sign in the value":                  {"A=b=c\n", internalconfig.EnvironmentInput{"A=b=c"}},
		"empty value":                               {"A=\n", internalconfig.EnvironmentInput{"A="}},
		"lines without a key":                       {"nonsense\n=x\n", internalconfig.EnvironmentInput{}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := parseDotenv(tc.content)
			assert.Equal(t, tc.want, got)
			assert.NotNil(t, got)
		})
	}
}

func writeHubConfig(t *testing.T, yaml, dotenv string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "hub.yaml")
	require.NoError(t, os.WriteFile(path, []byte(yaml), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"), []byte(dotenv), 0o600))
	return path
}

func TestDotenvPrecedence(t *testing.T) {
	unsetAmbientEnvPrefix(t, EnvironmentPrefix)
	path := writeHubConfig(t, "log_level: debug\npublic_url: https://yaml.example.com\n",
		"LEAPMUX_HUB_LOG_LEVEL=warn\nLEAPMUX_HUB_ADMIN_EMAIL=you@example.com\nLEAPMUX_HUB_LISTEN=:4001,:4002\nUNRELATED=x\n")
	args := []string{"--config", path}

	cfg, err := Load(args)
	require.NoError(t, err)
	assert.Equal(t, "warn", cfg.LogLevel, "the .env file wins over hub.yaml")
	assert.Equal(t, "https://yaml.example.com", cfg.PublicURL)
	assert.Equal(t, "you@example.com", cfg.AdminEmail)
	assert.Equal(t, []string{":4001", ":4002"}, cfg.Listen)

	t.Setenv("LEAPMUX_HUB_LOG_LEVEL", "error")
	cfg, err = Load(args)
	require.NoError(t, err)
	assert.Equal(t, "error", cfg.LogLevel, "the process environment wins over the .env file")

	cfg, err = Load(append(args, "--log-level", "info"))
	require.NoError(t, err)
	assert.Equal(t, "info", cfg.LogLevel, "a flag wins over every environment")
}

func TestDotenvWithManagedLayers(t *testing.T) {
	t.Parallel()
	path := writeHubConfig(t, "", "LEAPMUX_HUB_LOG_LEVEL=warn\nLEAPMUX_HUB_GOOGLE_CLIENT_ID=from-file\n")
	layers := internalconfig.EnvironmentLayers{{"LEAPMUX_HUB_LOG_LEVEL=error"}, {"LEAPMUX_HUB_GOOGLE_CLIENT_SECRET=from-layer"}}
	cfg, err := LoadWithOptions([]string{"--config", path}, LoadOptions{Environment: layers})
	require.NoError(t, err)
	assert.Equal(t, "error", cfg.LogLevel)
	assert.Equal(t, "from-file", cfg.GoogleClientID)
	assert.Equal(t, "from-layer", cfg.GoogleClientSecret)
	assert.Len(t, layers, 2)

	cfg, err = LoadWithOptions([]string{"--config", path}, LoadOptions{Environment: internalconfig.EnvironmentLayers{}})
	require.NoError(t, err)
	assert.Equal(t, "warn", cfg.LogLevel, "layers that read no environment still read the file")
}

func TestDotenvThatCannotBeReadStopsTheLoad(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".env"), 0o700))
	_, err := LoadWithOptions([]string{"--config", filepath.Join(dir, "hub.yaml")}, LoadOptions{Environment: internalconfig.EnvironmentLayers{}})
	require.ErrorContains(t, err, "read .env file")
}

func TestDotenvPathExpandsHome(t *testing.T) {
	t.Parallel()
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(home, "some", "hub", ".env"), dotenvPath("~/some/hub/hub.yaml"))
}

func TestLoadLogsTheDotenvPathAndNoValue(t *testing.T) {
	logs := testutil.CaptureDefaultLogger(t)
	path := writeHubConfig(t, "", "LEAPMUX_HUB_GOOGLE_CLIENT_SECRET=do-not-print\n")
	options := LoadOptions{Environment: internalconfig.EnvironmentLayers{}}
	_, err := LoadWithOptions([]string{"--config", path}, options)
	require.NoError(t, err)
	assert.Contains(t, logs.String(), "loaded settings from")
	assert.NotContains(t, logs.String(), "do-not-print")

	_, err = LoadWithOptions([]string{"--config", filepath.Join(t.TempDir(), "hub.yaml")}, options)
	require.NoError(t, err)
	assert.Contains(t, logs.String(), "no .env file at")
}
