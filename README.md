# LAN Party Launcher

A Windows launcher for LAN parties. Players open the .exe, type a name, and land in a shared lobby with a player list and chat. Anyone on a launcher PC picks a game and presses **Start for everyone**: their PC hosts, and every other launcher PC starts the game and connects to them.

Players on a Mac, Linux, or phone can open the lobby page in a browser (`http://<launcher-pc-ip>:28080`) to join the lobby and chat.

Games included:
- **Quake III Arena: Free-for-all** on [ioquake3](https://ioquake3.org/), The Longest Yard (q3dm17)
- **Unreal Tournament: Deathmatch** on the [OldUnreal 469 patch](https://github.com/OldUnreal/UnrealTournamentPatches), Deck16][

Game data files are not in this repository and must never be committed: they are commercial. Each player uses their own copy. See [dist/README.txt](dist/README.txt) for player setup.

### Bundle for your own PCs
`tools/make-bundle.ps1` builds the launcher and makes a ready-to-play folder and zip in `bundle/` from your own Quake III and Unreal Tournament GOTY disc images (ISO). It downloads ioquake3, the free Quake III point-release files and the OldUnreal patch, copies the game files off the discs, and unpacks the UT maps. `bundle/` and disc images are git-ignored. Only copy the bundle to PCs whose owners have their own copies of the games.

```
powershell -ExecutionPolicy Bypass -File tools\make-bundle.ps1 -Quake3Iso "D:\path\QUAKE III.iso" -UTIso "D:\path\UNREAL.iso"
```

## Releases
Publish a release on GitHub (Releases > Draft a new release, new tag like `v1.0.0`) or push a version tag. `.github/workflows/release.yml` then builds the exe and attaches `LANPartyLauncher.zip` to the release.

Players outside the LAN can join over the internet: they enter the host's public address on the name screen, and the host forwards UDP 28999 (lobby), UDP 27960 (Quake III) and UDP 7777-7778 (Unreal Tournament), plus optionally TCP 28080 for browser players. Details are in [dist/README.txt](dist/README.txt).

## How it works
- The .exe serves the lobby page on TCP 28080 and opens it in a chromeless Edge/Chrome window.
- Launchers find each other with UDP broadcast on port 28999 and share players, chat, and "start game" orders.
- A launcher given a lobby address sends those packets straight to that host, and the host relays them between its LAN and its linked launchers (one hop), so everyone shares one lobby.
- `launcher.json` (created next to the .exe on first run) holds the game list. `{name}` and `{host}` in arguments are replaced with the player's name and the host's IP; `{urlname}` is the name with spaces turned into `_`, for Unreal URLs. An existing `launcher.json` keeps its old game list: delete it to get the new defaults.

## Build
```
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui -s -w" -o build/LANPartyLauncher.exe .
```
`rsrc_windows_amd64.syso` holds the icon and manifest. To regenerate it:
`go run github.com/akavel/rsrc@latest -manifest launcher.manifest -ico icon.ico -arch amd64 -o rsrc_windows_amd64.syso`

For local testing on Linux/macOS, `LAUNCHER_NO_WINDOW=1 go run .` prints the lobby URL instead of opening a window.
