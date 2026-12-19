# LAN Party Launcher

A Windows launcher for LAN parties. Players open the .exe, type a name, and land in a shared lobby with a player list and chat. Anyone on a launcher PC picks a game and presses **Start for everyone**: their PC hosts, and every other launcher PC starts the game and connects to them.

Friends on the LAN can open `http://<host-ip>:28080` in a browser to download `LANPartyLauncher.exe` directly from the host PC (or join the lobby in their browser to chat). Once they run the launcher, it automatically syncs missing game files over the LAN with SHA-256 verification and shows live **Ready / Syncing** badges in the lobby.

Games included:
- **Quake II: Free-for-all** (no teams) using [Yamagi Quake II](https://www.yamagi.org/quake2/)
- **Team Fortress: 2fort CTF** (QuakeWorld) using [ezQuake](https://www.ezquake.com/) and [MVDSV](https://github.com/QW-Group/mvdsv), always on 2fort5

Game data files are not included; each player uses their own copy. See [dist/README.txt](dist/README.txt) for player setup.

## Releases
Publish a release on GitHub (Releases > Draft a new release, new tag like `v1.0.0`) or push a version tag. `.github/workflows/release.yml` then builds the exe and attaches `LANPartyLauncher.zip` and `LANPartyLauncher.exe` to the release.

Players outside the LAN can join over the internet: they enter the host's public address on the name screen, and the host forwards UDP 28999 (lobby), UDP 27910 (Quake II) and UDP 27500 (Team Fortress), plus optionally TCP 28080 for browser players. Details are in [dist/README.txt](dist/README.txt).

## How it works
- The .exe serves the lobby page and launcher download (`/download/launcher.exe`) on TCP 28080 and opens it in a chromeless Edge/Chrome window.
- Launchers find each other with UDP broadcast on port 28999 and share players, ready/syncing status, chat, and "start game" orders.
- Missing game files are pulled automatically from any ready LAN peer over HTTP (`/api/games/manifest` and `/api/games/file`) with SHA-256 verification and atomic `.part` writes.
- A launcher given a lobby address sends those packets straight to that host, and the host relays them between its LAN and its linked launchers (one hop), so everyone shares one lobby.
- `launcher.json` (created next to the .exe on first run) holds the game list. `{name}` and `{host}` in arguments are replaced with the player's name and the host's IP.

## Build
```
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui -s -w" -o build/LANPartyLauncher.exe .
```
`rsrc_windows_amd64.syso` holds the icon and manifest. To regenerate it:
`go run github.com/akavel/rsrc@latest -manifest launcher.manifest -ico icon.ico -arch amd64 -o rsrc_windows_amd64.syso`

For local testing on Linux/macOS, `LAUNCHER_NO_WINDOW=1 go run .` prints the lobby URL instead of opening a window.
