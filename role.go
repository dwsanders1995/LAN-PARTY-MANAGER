package main

const (
	RoleHost   = "host"
	RoleClient = "client"
)

// role is set at build time with -ldflags "-X main.role=client" for LANPartyClient.exe.
// Defaults to "host" for LANPartyHost.exe and local tests.
var role = RoleHost

func normalizeRole(r string) string {
	if r == RoleClient {
		return RoleClient
	}
	return RoleHost
}

func isHostRole(r string) bool {
	return normalizeRole(r) == RoleHost
}
