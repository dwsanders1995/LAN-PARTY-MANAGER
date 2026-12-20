package main

const (
	RoleHost   = "host"
	RoleClient = "client"
)

// RoleAsk builds the one launcher exe: it asks on every start whether this
// PC hosts or joins, with the last choice picked for you.
const RoleAsk = "ask"

// role is set at build time with -ldflags "-X main.role=ask" for the release
// exe (or host/client for single-role builds). Defaults to "host" for local
// tests. An "ask" build sets it to host or client once the player chooses.
var role = RoleHost

// unified reports a launcher built as one exe for both roles.
var unified bool

// version is set at build time with -ldflags "-X main.version=v1.5.1" by the release workflow.
var version = "dev"

func normalizeRole(r string) string {
	if r == RoleClient {
		return RoleClient
	}
	return RoleHost
}

func isHostRole(r string) bool {
	return normalizeRole(r) == RoleHost
}
