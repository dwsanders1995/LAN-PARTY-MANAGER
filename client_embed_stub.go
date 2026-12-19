//go:build !embedclient

package main

// embeddedClientExe is empty in dev/test builds; release builds of LANPartyHost.exe
// pass -tags embedclient to embed LANPartyClient.exe.
var embeddedClientExe []byte
