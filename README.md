# LAN Party Launcher

A Windows launcher for LAN parties. Players open the .exe, type a name, and land in a shared lobby with a player list and chat. Anyone on a launcher PC picks a game and presses **Start for everyone**: their PC hosts, and every other launcher PC starts the game and connects to them.

Only one PC needs the game files set up. Friends download `LANPartyLauncher.exe` straight from the host's lobby page, and their launcher pulls the game files from the host over the LAN automatically.

Supported games:
- **Quake III Arena: Free-for-all** on [ioquake3](https://ioquake3.org/), The Longest Yard (q3dm17)
- **Unreal Tournament: Deathmatch** on the [OldUnreal 469 patch](https://github.com/OldUnreal/UnrealTournamentPatches), Deck16][

The game engines and game data are not in this repository, and game data must never be committed: it is commercial. See [Setting up the games](#setting-up-the-games).

## Getting started

**Host (one PC):**
1. Download `LANPartyLauncher.exe` from [GitHub Releases](https://github.com/dwsanders1995/LAN-PARTY-MANAGER/releases).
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
- **Removing players:** The player at a host launcher PC (one that didn't join by typing an address on the name screen) sees **Remove** next to everyone else. A removed player is dropped back to the name screen and can rejoin any time. Players who joined by address and browser players can't remove anyone. It doesn't affect a game that's already running.
- **Finding your own copies:** At startup the launcher looks for games you already own in your Steam libraries, GOG installs and usual install folders (Program Files, `C:\Games`, `C:\GOG Games`, the drive root), and copies their data into `games\`. If it can't find one, press **Locate game folder** on that game and pick where you installed it; picking a folder inside it or the folder above it works too. For Unreal Tournament it also copies the game program (`System`) when this launcher doesn't have one. Quake III's program, ioquake3, still comes from LAN sync or the bundle.
- **Bundled Quake III engine:** The launcher carries the open-source ioquake3 engine (`engines/quake3`, GPLv2, see `engines/NOTICE.txt`) and writes it into the Quake III folder at startup, when the folder changes, and before each launch, without overwriting anything. Players only need their own `baseq3\pak*.pk3` files. Steam's `quake3.exe` won't run outside Steam ("Failed to find Steam"), so it is never needed.
- **Clear chat:** The host (same rule as **Remove**) sees **Clear chat** above the chat. It empties the chat on every launcher in the lobby and leaves a line saying who cleared it.
- **Change game folder:** Each game shows the folder it runs from. **Change game folder** points it at another folder on this PC that already holds the game (for example your Steam or GOG install), without copying anything; **Use default folder** switches back to `games\` next to the launcher. The choice is saved as the game's `dir` in `launcher.json`.
- **Icon:** `rsrc_windows_amd64.syso` gives the exe its icon, and `web/icon.png` is the lobby window's icon. To change it, replace the PNGs in `winres\` (and `web/icon.png`) and regenerate the `.syso` as shown under Build.
- **Setup guide link:** Players who open the "Not on the same network as the host?" box, or who joined by address, see a link to the host's setup guide. Set `setupGuideURL` in `launcher.json` to change it, or to `""` to hide it.

## Setting up the games

Do this once on the host PC. Other PCs on the LAN then sync the files automatically. The game data is commercial, so it comes from your own copy of each game (Quake III is sold on Steam and GOG; Unreal Tournament on GOG or the original CDs). The engines are free. Folders are relative to the folder holding `LANPartyLauncher.exe`. Because LAN sync hands these files to every launcher on the network, only run it with friends who own the games too.

**Have the Quake III and UT GOTY discs as ISO files?** `tools/make-bundle.ps1` does all of the steps below: it builds the launcher and makes a ready-to-play folder and zip in `bundle/` (git-ignored).
```
powershell -ExecutionPolicy Bypass -File tools\make-bundle.ps1 -Quake3Iso "D:\path\QUAKE III.iso" -UTIso "D:\path\UNREAL.iso"
```

**Quake III Arena: Free-for-all** → `games\quake3\`
1. Download ioquake3 for Windows from https://ioquake3.org/get-it/ and unzip it so `ioquake3.x86_64.exe` is directly in `games\quake3\`.
2. Download the free point-release files from https://files.ioquake3.org/quake3-latest-pk3s.zip and put its `baseq3` files (`pak1.pk3`–`pak8.pk3`) in `games\quake3\baseq3\`.
3. Copy `baseq3\pak0.pk3` from your own Quake III into `games\quake3\baseq3\`. If you own it on Steam, the launcher copies it when it starts.

**Unreal Tournament: Deathmatch** → `games\ut\`
1. Download the OldUnreal UT 469 patch (Windows x86 zip) from https://github.com/OldUnreal/UnrealTournamentPatches/releases and unzip it into `games\ut\`, so you get `games\ut\System\UnrealTournament.exe`.
2. Copy the `Maps`, `Textures`, `Sounds` and `Music` folders from your own Unreal Tournament into `games\ut\`. Maps on the CD end in `.unr.uz`: from `games\ut\System` run `ucc decompress ..\Maps\*.uz` and move the `.unr` files it makes into `games\ut\Maps\`.

The lobby shows **Ready on this PC** under each game once its required files are found.

## Players outside your network (over the internet)

Remote players need the launcher and the game files. On the name screen they open **Not on the same network as the host?** and type the host's public IP address. They then share the lobby and chat with everyone, and **Start for everyone** brings them into the game too.

The host forwards these ports on their router to the host PC's LAN IP:
- UDP 28999: lobby (required)
- UDP 27960: Quake III Arena (required for Quake III)
- UDP 7777-7778: Unreal Tournament (required for Unreal Tournament)
- TCP 28080: lobby web page (optional, only for browser players outside your network; anyone with the address can open the lobby page)

Remote players don't need to forward anything. Notes:
- The PC with the forwarded ports must be the one that presses **Start for everyone**. Remote players can't reach a game hosted by another LAN PC.
- Give the host PC a fixed LAN IP (a DHCP reservation in the router) so the port forwarding keeps pointing at it.
- LAN game-file sync is meant for PCs on the same network.

## Configuration

`launcher.json` is created next to the .exe on first run. In it you can change the start map, max players, ports, or add games (any game that can be started with a "connect to IP" command line works). `{name}` and `{host}` in arguments are replaced with the player's name and the host's IP; `{urlname}` is the name with spaces turned into `_`, for Unreal URLs. If `games` is missing or empty, the default game list is used, but a `launcher.json` from an older version keeps its old games: delete it once to get Quake III and Unreal Tournament. `lobbyAddress` is the remote lobby this PC links to (set from the name screen).

Ports used: TCP 28080 (lobby page, launcher download, LAN game sync), UDP 28999 (lobby), UDP 27960 (Quake III), UDP 7777-7778 (Unreal Tournament).

## How it works

- The .exe serves the lobby page and the launcher download (`/download/launcher.exe`) on TCP 28080 and opens the page in a chromeless Edge/Chrome window. The web UI is built into the .exe.
- Launchers find each other with UDP broadcast on port 28999 and share players, ready/syncing status, chat, and "start game" orders.
- A launcher given a lobby address sends those packets straight to that host, and the host relays them between its LAN and its linked launchers (one hop), so everyone shares one lobby.

## Releases

Publish a release on GitHub (**Releases → Draft a new release**, with a new tag like `v1.1.0`) or push a version tag. `.github/workflows/release.yml` then builds the exe and attaches `LANPartyLauncher.exe` to the release.

## Build

```
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui -s -w" -o build/LANPartyLauncher.exe .
```
`rsrc_windows_amd64.syso` holds the icon and manifest. To regenerate it after changing the PNGs in `winres\` or `launcher.manifest`:
`go run ./tools/winicon -o rsrc_windows_amd64.syso -manifest launcher.manifest -ico icon.ico winres\icon-16.png winres\icon-32.png winres\icon-48.png winres\icon-256.png`

For local testing on Linux/macOS, `LAUNCHER_NO_WINDOW=1 go run .` prints the lobby URL instead of opening a window.
