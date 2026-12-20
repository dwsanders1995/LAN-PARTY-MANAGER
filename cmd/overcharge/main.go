// Command overcharge runs an Overcharge match on its own, without the LAN
// Party Launcher: it serves the game on port 27970 and opens it in the
// browser. Friends on the LAN open http://<this-pc>:27970 to join.
package main

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"time"

	"lanlauncher/arena"
)

func main() {
	port := flag.Int("port", 27970, "TCP port to serve the game on")
	bots := flag.Int("bots", 4, "bots fill the match up to this many players")
	frags := flag.Int("frags", 20, "frag limit")
	minutes := flag.Int("minutes", 10, "time limit in minutes")
	noBrowser := flag.Bool("no-browser", false, "don't open the game in a browser")
	flag.Parse()

	cfg := arena.DefaultConfig()
	cfg.MinPlayers, cfg.FragLimit, cfg.TimeLimit = *bots, *frags, time.Duration(*minutes)*time.Minute
	srv := arena.New(cfg)
	// on its own there is no lobby to go back to: End game sends everyone
	// out, and a fresh match is ready a moment later
	srv.OnEndRequested = func(by string) {
		srv.StopWithMessage(by + " (the host) ended the game.")
		time.Sleep(3 * time.Second)
		srv.Start()
	}
	srv.Start()

	ln, err := net.Listen("tcp4", fmt.Sprintf(":%d", *port))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Could not open the game port:", err)
		os.Exit(1)
	}
	fmt.Println("Overcharge is running. Players on your network can join at:")
	for _, ip := range localIPs() {
		fmt.Printf("  http://%s:%d\n", ip, *port)
	}
	fmt.Println("Close this window to end the match.")
	if !*noBrowser {
		openBrowser(fmt.Sprintf("http://127.0.0.1:%d/", *port))
	}
	http.Serve(ln, srv.Handler())
}

func localIPs() []string {
	var out []string
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil && !ipn.IP.IsLinkLocalUnicast() {
				out = append(out, ipn.IP.String())
			}
		}
	}
	return out
}

func openBrowser(url string) {
	switch runtime.GOOS {
	case "windows":
		exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		exec.Command("open", url).Start()
	default:
		exec.Command("xdg-open", url).Start()
	}
}
