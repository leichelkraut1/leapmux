package config

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	internalconfig "github.com/leapmux/leapmux/internal/config"
)

// dotenvPath returns the .env file beside the config file.
func dotenvPath(configPath string) string {
	return filepath.Join(filepath.Dir(internalconfig.ExpandHome(configPath)), ".env")
}

// readDotenv returns the entries of a .env file. A missing file reports false.
func readDotenv(path string) (internalconfig.EnvironmentInput, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read .env file: %w", err)
	}
	return parseDotenv(string(data)), true, nil
}

// parseDotenv reads `KEY=value` lines. A line that starts with `#` is a
// comment, one pair of quotes around a value is dropped, and nothing is
// interpolated.
//
// The result is never nil, because a nil input means the process environment.
func parseDotenv(content string) internalconfig.EnvironmentInput {
	entries := internalconfig.EnvironmentInput{}
	// Windows editors can put a byte order mark before the first key.
	for line := range strings.Lines(strings.TrimPrefix(content, "\ufeff")) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !found || key == "" {
			continue
		}
		entries = append(entries, key+"="+unquote(strings.TrimSpace(value)))
	}
	return entries
}

func unquote(value string) string {
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
		return value[1 : len(value)-1]
	}
	return value
}

// withDotenv puts the .env file below the other layers, so a real environment
// variable wins over it.
func withDotenv(dotenv internalconfig.EnvironmentInput, layers internalconfig.EnvironmentLayers) internalconfig.EnvironmentLayers {
	if layers == nil {
		return internalconfig.EnvironmentLayers{dotenv, nil}
	}
	return append(internalconfig.EnvironmentLayers{dotenv}, layers...)
}

// logDotenv states which .env file applies, because its folder depends on the
// account that runs the Hub. It never logs a value.
func logDotenv(path string) {
	if _, err := os.Stat(path); err != nil {
		slog.Info("no .env file at " + path)
		return
	}
	slog.Info("loaded settings from " + path)
}
