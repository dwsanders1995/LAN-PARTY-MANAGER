package main

const (
	RoleHost   = "host"
	RoleClient = "client"
)

// role is set at build time with -ldflags "-X main.role=client" for LANPartyClient.exe.
// Defaults to "host" for LANPartyHost.exe and local tests.
var role = RoleHost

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
