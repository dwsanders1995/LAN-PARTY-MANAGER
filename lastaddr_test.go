package main

import (
	"os"
	"testing"
)

func TestPreviousAddressKept(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("APPDATA", os.Getenv("XDG_CONFIG_HOME"))
	cfg := Config{}
	if got := previousAddress(cfg); got != "" {
		t.Fatalf("fresh PC offers %q", got)
	}
	rememberAddress(&cfg, "203.0.113.5")
	cfg.LobbyAddress = "203.0.113.5"
	// a later join on the LAN leaves the address empty
	cfg.LobbyAddress = ""
	rememberAddress(&cfg, "")
	if got := previousAddress(cfg); got != "203.0.113.5" {
		t.Fatalf("after a LAN join the join screen offers %q", got)
	}
	// a new launcher version in another folder starts with an empty config
	if got := previousAddress(Config{}); got != "203.0.113.5" {
		t.Fatalf("a new launcher offers %q", got)
	}
}
