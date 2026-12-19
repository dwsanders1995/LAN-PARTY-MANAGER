//go:build embedclient

package main

import _ "embed"

//go:embed clientbin/LANPartyClient.exe
var embeddedClientExe []byte
