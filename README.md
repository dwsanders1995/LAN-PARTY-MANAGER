# LAN Party Launcher

A Windows launcher for LAN parties. Players open the .exe, type a name, and land in a shared lobby with a player list and chat. Anyone on a launcher PC picks a game and presses **Start for everyone**: their PC hosts, and every other launcher PC starts the game and connects to them.

Only one PC needs the game files set up. Friends download `LANPartyLauncher.exe` straight from the host's lobby page, and their launcher pulls the game files from the host over the LAN automatically.

Supported games:
- **Quake II: Free-for-all** (no teams) using [Yamagi Quake II](https://www.yamagi.org/quake2/)
- **Team Fortress: 2fort CTF** (QuakeWorld) using [ezQuake](https://www.ezquake.com/) and [MVDSV](https://github.com/QW-Group/mvdsv), always on 2fort5

The game engines and game data are not bundled; see [Setting up the games](#setting-up-the-games).

## Getting started

**Host (one PC):**
1. Download `LANPartyLauncher.exe` from [GitHub Releases](https://github.com/dwsanders1995/LAN-PARTY-MANAGER/releases) (or the zip, which also includes `README.txt` and empty `games\` folders).
2. Put it in its own folder and double-click it. Windows SmartScreen may ask **More info → Run anyway** the first time, because the .exe isn't signed.
3. If Windows Firewall asks, tick **Private networks** and press **Allow**, for the launcher and for each game.
4. Type your name and enter the lobby. Set up the games as described below. The lobby shows the address friends can open, for example `http://192.168.1.20:28080`.

**Friends on the same network:**
1. Open the host's address (`http://<host-ip>:28080`) in a browser and click **Download LANPartyLauncher.exe**.
2. Put the .exe in its own folder and run it, then type a name.
3. The launcher finds the host on the LAN and downloads any missing game files into its `games\` folder. The player badge changes from **Syncing** to **Ready** when it's done.

Players on a Mac, Linux, or phone can open the same address to join the lobby and chat in a browser. The games themselves run on Windows launcher PCs.

## Game files and LAN sync

- **Automatic sync:** A launcher that is missing a game looks for another launcher on the LAN that advertises it as ready. It downloads the files over HTTP (`/api/games/manifest` and `/api/games/file`), checks each file's SHA-256 hash, and writes files atomically through `.part` temp files. When a game finishes, the launcher re-announces it as ready so other PCs can sync from it too.
- **Verify & repair:** Readiness is based on the required files being present, so a damaged file can still show as ready. On a ready game, click **Verify & repair** (shown when another LAN PC has that game) to re-check every file against that PC's hashes and replace any that differ, including same-size corruption. **Sync now** and **Retry sync** appear for missing games or failed syncs.
- **Lobby badges:** Each player on a launcher PC gets a **Ready**, **Syncing**, or **Not ready** badge for the selected game, so the host can see when everyone has the files before pressing **Start for everyone**.

## Setting up the games

Do this once on the host PC. Other PCs on the LAN then sync the files automatically. The game data is commercial, so it comes from your own copy of each game (Quake and Quake II are sold on Steam and GOG). The engines are free and open source. Folders are relative to the folder holding `LANPartyLauncher.exe`.

**Quake II: Free-for-all** → `games\quake2\`
1. Download Yamagi Quake II for Windows (64-bit) from https://www.yamagi.org/quake2/ and unzip it so `yquake2.exe` is directly in `games\quake2\`.
2. If you own Quake II on Steam, the launcher copies `baseq2` (`pak0.pak`, `pak1.pak`, `pak2.pak`, `players`) from your Steam library into `games\quake2\baseq2` when it starts. Otherwise copy the `baseq2` folder from your own copy (GOG, CD) there.

**Team Fortress: 2fort CTF** → `games\quake\`
1. Download the ezQuake client from https://www.ezquake.com/ and put `ezquake.exe` in `games\quake\`.
2. Download MVDSV from https://github.com/QW-Group/mvdsv/releases and put `mvdsv.exe` in `games\quake\`. Only the PC hosting the match needs it, but it's simplest to have it everywhere.
3. Copy the `id1` folder (`pak0.pak` and `pak1.pak`) from your own Quake install into `games\quake\`.
4. Put the Team Fortress mod in `games\quake\fortress\`. It needs `qwprogs.dat` and `maps\2fort5.bsp`.

The lobby shows **Ready on this PC** under each game once its required files are found.

## Players outside your network (over the internet)

Remote players need the launcher and the game files. On the name screen they open **Not on the same network as the host?** and type the host's public IP address. They then share the lobby and chat with everyone, and **Start for everyone** brings them into the game too.

The host forwards these ports on their router to the host PC's LAN IP:
- UDP 28999: lobby (required)
- UDP 27910: Quake II (required for Quake II)
- UDP 27500: Team Fortress (required for Team Fortress)
- TCP 28080: lobby web page (optional, only for browser players outside your network; anyone with the address can open the lobby page)

Remote players don't need to forward anything. Notes:
- The PC with the forwarded ports must be the one that presses **Start for everyone**. Remote players can't reach a game hosted by another LAN PC.
- Give the host PC a fixed LAN IP (a DHCP reservation in the router) so the port forwarding keeps pointing at it.
- LAN game-file sync is meant for PCs on the same network.

## Configuration

`launcher.json` is created next to the .exe on first run. In it you can change the start map, max players, ports, or add games (any game that can be started with a "connect to IP" command line works). `{name}` and `{host}` in arguments are replaced with the player's name and the host's IP. If `games` is missing or empty, the default game list is used. `lobbyAddress` is the remote lobby this PC links to (set from the name screen).

Ports used: TCP 28080 (lobby page, launcher download, LAN game sync), UDP 28999 (lobby), UDP 27910 (Quake II), UDP 27500 (Team Fortress).

## How it works

- The .exe serves the lobby page and the launcher download (`/download/launcher.exe`) on TCP 28080 and opens the page in a chromeless Edge/Chrome window. The web UI is built into the .exe.
- Launchers find each other with UDP broadcast on port 28999 and share players, ready/syncing status, chat, and "start game" orders.
- A launcher given a lobby address sends those packets straight to that host, and the host relays them between its LAN and its linked launchers (one hop), so everyone shares one lobby.

## Releases

Publish a release on GitHub (**Releases → Draft a new release**, with a new tag like `v1.1.0`) or push a version tag. `.github/workflows/release.yml` then builds the exe and attaches both `LANPartyLauncher.exe` and `LANPartyLauncher.zip` to the release.

## Build

```
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui -s -w" -o build/LANPartyLauncher.exe .
```
`rsrc_windows_amd64.syso` holds the icon and manifest. To regenerate it:
`go run github.com/akavel/rsrc@latest -manifest launcher.manifest -ico icon.ico -arch amd64 -o rsrc_windows_amd64.syso`

For local testing on Linux/macOS, `LAUNCHER_NO_WINDOW=1 go run .` prints the lobby URL instead of opening a window.
