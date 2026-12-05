package main

import (
	"fmt"
	"os"
	"testing"
)

// TestMain points every per-user folder (config, data, cache, home) to a
// temporary directory, so no test can read or write the real EduSync data
// through a default path (webhooks.json, secret.key… were written there).
func TestMain(m *testing.M) {
	racine, err := os.MkdirTemp("", "edusync-test-home-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for variable, sous := range map[string]string{
		"XDG_CONFIG_HOME": "config", "XDG_DATA_HOME": "data", "XDG_CACHE_HOME": "cache",
		"APPDATA": "appdata", "LOCALAPPDATA": "localappdata",
	} {
		_ = os.Setenv(variable, racine+string(os.PathSeparator)+sous)
	}
	code := m.Run()
	_ = os.RemoveAll(racine)
	os.Exit(code)
}
