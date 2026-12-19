package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

// gogInstallPaths lists the folders of every game installed with GOG.
func gogInstallPaths() []string {
	if os.Getenv("LAN_GAMES_ROOT") != "" { // testing: only look there
		return nil
	}
	var out []string
	for _, key := range []string{`SOFTWARE\WOW6432Node\GOG.com\Games`, `SOFTWARE\GOG.com\Games`} {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, key, registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			continue
		}
		subs, _ := k.ReadSubKeyNames(-1)
		k.Close()
		for _, s := range subs {
			gk, err := registry.OpenKey(registry.LOCAL_MACHINE, key+`\`+s, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			if p, _, err := gk.GetStringValue("path"); err == nil && p != "" {
				out = append(out, p)
			}
			gk.Close()
		}
	}
	return out
}

// commonInstallRoots lists folders games are usually installed under.
func commonInstallRoots() []string {
	if p := os.Getenv("LAN_GAMES_ROOT"); p != "" { // for testing
		return []string{p}
	}
	roots := []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles")}
	for _, d := range []string{"C", "D", "E"} {
		roots = append(roots, d+`:\`, d+`:\Games`, d+`:\GOG Games`, d+`:\Program Files (x86)\GOG Galaxy\Games`)
	}
	var out []string
	for _, r := range roots {
		if r != "" {
			out = append(out, r)
		}
	}
	return out
}

// pickFolder shows a Windows folder picker on top of the lobby window and
// returns the chosen folder, or "" if the player cancelled.
func pickFolder(title string) (string, error) {
	script := `Add-Type -AssemblyName System.Windows.Forms
$owner = New-Object System.Windows.Forms.Form -Property @{TopMost = $true; ShowInTaskbar = $false}
$d = New-Object System.Windows.Forms.FolderBrowserDialog
$d.Description = $env:LAN_PICK_TITLE
$d.ShowNewFolderButton = $false
if ($d.ShowDialog($owner) -eq 'OK') { [Console]::Out.Write($d.SelectedPath) }`
	ps := filepath.Join(os.Getenv("SystemRoot"), `System32\WindowsPowerShell\v1.0\powershell.exe`)
	cmd := exec.Command(ps, "-NoProfile", "-NonInteractive", "-STA", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.Env = append(os.Environ(), "LAN_PICK_TITLE="+title)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New("couldn't open the folder picker: " + err.Error())
	}
	return strings.TrimSpace(string(out)), nil
}
