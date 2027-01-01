package ui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"testing"
)

// TestMain points every per-user folder (config, data, cache, home) to a
// temporary directory, so no test can read or write the real EduSync data
// through a default path (webhooks.json, secret.key… were written there).
//
// Names are never looked up on the network: dc1.edusync.local must fail at once,
// while a ".local" name can wait several seconds for an mDNS answer.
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
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("no network in the tests")
	}}
	code := m.Run()
	_ = os.RemoveAll(racine)
	os.Exit(code)
}
