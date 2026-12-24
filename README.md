# LAN Party Launcher

A Windows LAN party launcher. One exe, `LANParty-<version>.exe` (for example `LANParty-v1.7.2.exe`), runs on every PC: when it starts, the player picks **Host a party** or **Join a party**. It remembers the last pick, and the player can change it each time they open it.

- **Host:** Runs on one PC that owns the game folders. Serves the lobby page, offers the launcher to friends over HTTP, shares game files over the LAN, and starts matches for everyone.
- **Join (Client):** Runs on every other PC. Zero folder setup required—automatically discovers the Host on the LAN, mirrors the Host's game folders into its own local `games\` directory, and launches games when the Host starts a match.

Supported default games:
- **Overcharge: Arena Shooter**, an original arena shooter with five game modes built into the launcher. It runs in a browser window, so there is nothing to install or sync. See [Overcharge](#overcharge).
- **Quake III Arena** (ioquake3 or your own quake3.exe), **Call of Duty 2** and **Call of Duty 4**: the host's game starts a server and everyone's game connects to it.
- **Team Fortress Classic**: the host's game starts a server on 2fort and everyone's own copy connects to it.
- **Diablo II**, **Golf With Your Friends**, **Need for Speed: Underground 2**: everyone's game opens; the host creates a LAN game in it and the others join from the game's LAN list.
- **Halo: Combat Evolved**: everyone who joins connects to the host's game automatically (`-connect <host>:2302`). The host picks the map and gametype in the launcher, and the host's own Halo starts that match automatically (`-console -exec lpm_host_init.txt` with `sv_map`). If Halo's dedicated server (`haloceded.exe` or `haloded.exe`) is in the Halo folder, the launcher runs the match on it instead, and the host's own Halo joins it.
- **Burnout 3: Takedown** and **Twisted Metal: Black**, played through an emulator (such as PCSX2) kept in their GAMES folder with your own disc image. The launcher opens the emulator with the disc image it finds there.

## Release layout

Each release has a `LAN-LAUNCHER-V<version>.zip` that unzips to:

```
LAN LAUNCHER V1.6.1\
  README.txt
  LAUNCHER\   LANParty-<version>.exe, Overcharge-<version>.exe
  GAMES\      BURNOUT_3, COD_2, COD_4, DIABLO_2, GOLF_WITH_FRIENDS, HALO, NFSU2, QUAKE_3, TEAM_FORTRESS_CLASSIC, TWISTED_METAL_BLACK
```

A launcher in a folder named `LAUNCHER` uses the `GAMES` folder beside it; otherwise it uses a `GAMES` folder next to the exe. A game counts as present when its program is in its folder, or up to three folders down (so a whole install folder can be dropped in). The lobby's **Pick a game** list shows each game as found or missing, rescans every 15 seconds, and has a **Scan and verify** button. `tools/package-release.sh` builds the zip.

## Lobby features

- **Host address:** the Host's lobby shows both addresses clients connect to, each with a **Copy** button: the **Local** (LAN) address for players on your network and the **Public** (internet) address for remote players. The public address is looked up from api.ipify.org every 10 minutes. The lobby only ever shows the player names people type, never a PC's computer name.
- **Scoreboard:** Overcharge match winners are recorded automatically (bots don't count); for other games the host picks the winner and presses **Record win**. It is saved as `scoreboard.json` next to the launcher exe and every Client shows the Host's scoreboard.
- **Panels you can arrange:** drag the gaps between the columns to make them wider or narrower, drag a panel's bottom-right corner to make it taller or shorter, and press **–** to minimize a panel to its title bar (press **+** or the bar to bring it back). The layout is remembered on each PC; **Default view** at the top puts everything back. The games are a list in the middle column, and the host's **Start ... for everyone** button stays pinned at the top center of the window.
- **Connection timers:** each player shows how long they've been in the lobby.
- **Controllers:** Xbox and PlayStation controllers work in the launcher's menus (d-pad or left stick to move, A/Cross to press, B/Circle to back out), with a *Controller connected* badge.
- **Up to 4 players per PC:** any mix of keyboard and mouse and controllers (for example keyboard and mouse plus three controllers). Each extra player presses **Start** (Menu/Options) on their controller in the lobby and types a name, which ties that name to that controller. Overcharge then plays in split screen, one view per player, each driven by that player's device. Call of Duty 4 does too, with one borderless window per player; its controllers must be Xbox-type ones. On its class screen, press Up and then A.

Game engines and commercial game data are **not** bundled in this repository. Point the Host at your own game folders (or copy them into `games\` next to the launcher exe), and Clients mirror them automatically.

## Requirements

- **Operating system:** Windows 10 or 11 (64-bit) with Microsoft Edge or Google Chrome installed for the launcher window. *(Mac, Linux, and phones can join the lobby chat in any browser, but games launch on Windows PCs only.)*
- **Host PC:**
  - Your own game engines and data files for each game you want to host and share (not bundled in this repo):
    - **Quake III Arena:** `quake3.zip` (unpacked into the folder automatically the first time the game starts or is joined; the zip itself is kept), or `ioquake3.x86_64.exe` (or `quake3.exe`) and `baseq3\pak0.pk3`.
    - **Halo: Combat Evolved:** `Halo.zip` (unpacked into `GAMES\HALO` automatically the first time the game starts or is joined; the zip itself is kept), or your Halo PC / Halo Custom Edition install with `halo.exe` or `haloce.exe`. Each PC can pick its **Monitor**, **Display mode** (Borderless, Windowed or Fullscreen), **Resolution** and **Refresh rate** in the lobby (saved on that PC); with several monitors, split-screen players can each get their own monitor; the launcher starts Halo with `-vidmode <width>,<height>,<refresh>`, and any game's arguments can use `{width}`, `{height}`, `{refresh}` or `{fps}`. Halo ignores `-vidmode` when it is also started windowed, so Borderless and Fullscreen run Halo fullscreen (on the chosen monitor with `-adapter`); only Windowed adds `-window`. Joiners get `-connect <host>:2302` and `-cport` defaults to 2303. The host picks the Halo map and gametype in the launcher: the launcher writes `init.txt` (`sv_map <map> "<gametype>"`) in the folder Halo starts from, keeping the player's own `init.txt` as `init.txt.lpm-backup`, and starts the host's Halo with `-console`. Halo's client runs `init.txt` on startup, which loads straight into that match on UDP 2302. When Halo closes, the player's own `init.txt` is put back (and a leftover launcher `init.txt` is also cleared before joining, so it can never auto-host by accident). If Halo's dedicated server (`haloceded.exe` for Custom Edition, `haloded.exe` for Halo PC) is also in `GAMES\HALO`, the launcher writes `lpm_init.txt` (server name, `sv_public 0`, `sv_maxplayers 16`, the chosen map and gametype) and runs the match on the dedicated server on UDP 2302 instead.
    - **Team Fortress Classic:** `Half-Life.zip` or a Half-Life install with `hl.exe` and `tfc/` (Steam-free Xash3D FWGS is bundled and prepared automatically).
    - **Call of Duty 2:** `CoD2MP_s.exe` and game files.
    - **Call of Duty 4:** `COD_4.zip` (unpacked into `GAMES\COD_4` automatically the first time the game starts or is joined; the zip itself is kept), or `iw3mp.exe` and game files.
        - **CoD4x (optional):** with a version 1.7 game set up for [CoD4x](https://github.com/callofduty4x/CoD4x_Server), the host's launcher runs the CoD4x server and everyone joins it, with every class, gun, attachment and perk unlocked. The game folder needs `cod4x18_dedrun.exe`, CoD4x's `mss32.dll` with the game's own renamed to `miles32.dll`, and the client 21.8 files plus `launcher.dll` in a `cod4x` folder. Without them the game is hosted as before. If Windows Firewall asks about `cod4x18_dedrun` on the host PC, allow it on private networks.
  - Allow the launcher (`LANParty-<version>.exe`) and each game through Windows Firewall (**Private networks**).
  - **For remote / internet play:** Forward **UDP 28999** (lobby), **TCP 28080** (lobby page, Client download, and remote game-file sync), and the game ports (**TCP 27970** for Overcharge, **UDP 27960** for Quake III, **UDP 7777–7778** for Unreal Tournament, **UDP 2302** for Halo) on your router to the Host PC's LAN IP. *(Note: while TCP 28080 is forwarded publicly, anyone with your IP can reach the lobby page and download files.)*
- **Client PCs:**
  - No game files or folder setup required—just the launcher exe and enough free disk space in its folder for the Host's synced games.
  - Allow the launcher and each synced game through Windows Firewall (**Private networks**).
  - Close any older pre-`v1.5.0` `LANPartyLauncher.exe` holding port `28080` before launching.
- **Building from source:** Go 1.24 or newer.

## Getting started

**Host (one PC):**
1. Download the release zip (or `LANParty-<version>.exe`) from [GitHub Releases](https://github.com/dwsanders1995/LAN-PARTY-MANAGER/releases).
2. Put it in its own folder, double-click it and pick **Host a party**. Windows SmartScreen may ask **More info → Run anyway** the first time, because the .exe isn't signed.
3. If Windows Firewall asks, tick **Private networks** and press **Allow**, for the launcher and for each game.
4. Type your name and enter the lobby. Use **Change game folder** (or **Locate game folder**) to point each game at your install folder, or copy your game files into `games\quake3\` / `games\ut\`.
5. Share the lobby URL shown at the bottom (e.g. `http://192.168.1.20:28080`).

**Friends on the same network (Clients):**
1. Open the host's address (`http://<host-ip>:28080`) in a browser and click **Download the launcher** (or grab it from GitHub Releases).
2. Put it in its own folder, run it, pick **Join a party**, and type a name.
3. The Client automatically finds the Host on the LAN and syncs each ready game into its local `games\` folder. Once synced, your badge turns **Ready** and you'll launch automatically when the Host presses **Start for everyone**.

Players on a Mac, Linux, or phone can open the Host's address to join the lobby and chat in a browser. The games themselves run on Windows launcher PCs.

## Host vs. Client roles

- **Host (picked "Host a party"):**
  - Owns source game folders (via **Change game folder**, **Locate game folder**, or `launcher.json`).
  - Serves `/download/client.exe` (the launcher exe itself), `/api/games/manifest`, and `/api/games/file`.
  - Can press **Start for everyone**, **Remove** players, and **Clear chat**.
  - Never syncs game files from any peer.
  - Posts a warning in chat if a second Host launcher appears on the same LAN.
- **Client (picked "Join a party"):**
  - Always syncs strictly from the connected peer advertising `role: "host"` (never from another Client), whether that Host is on the LAN, a VPN, or linked over the internet.
  - Returns `404` on `/download/*`, `/api/games/manifest`, and `/api/games/file`.
  - Never shows folder pickers, Steam/GOG auto-import, or host admin controls.
  - Preserves local runtime/user files (`*.ini`, `*.cfg`, `*.log`, `q3config*`) during sync so your personal settings aren't overwritten.
  - Uses capped exponential backoff (30s, 1m, 2m, 5m; pauses after 4 failures) with a manual **Retry sync** button and **Verify & repair** against the Host.

## Overcharge

Overcharge is an open-source free-for-all arena shooter made for this launcher, in the style of the classic arena shooters: fast movement, strafe-jumping, launch pads and rocket jumps. Its arenas, weapons, models and sounds are all original; every sound is synthesized in the browser, except the announcer's "Final WEAPON" line, which is computer-made speech (the [Piper](https://github.com/rhasspy/piper) voice "norman", trained on public domain LibriVox recordings).

- **Arenas:** **Starfall** (platforms floating in space; falling off is death), **Foundry** (a walled yard with decks and catwalks; getting past or on top of its walls is death), **Dustworks** (a small desert works yard round a tiered tower), **Topside** (two rooftops high over a city at dusk, one still under construction) and **Concourse** (an airport terminal on three floors), **Backrooms** (a yellow-wallpapered office maze under fluorescent panels, with hub chambers joined by looping corridors) and **Test Chamber** (an Aperture-style lab with a sunken floor, catwalks, glass observation galleries and blue and orange faith plates). All have a gritty, chunky-pixel 90s arena look.
- **Arena vote:** every match opens with a 20-second vote screen, and the 12-second break after a match is a vote too. Click an arena, press its number, or use LB / RB on a controller; most votes wins and a tie keeps the current arena. The host can press **Host: start now**, or pick an arena in the Esc menu to switch right away.
- **Map size:** the host picks **Small** (one arena), **Medium** (4 copies joined together) or **Large** (8 copies) under Overcharge in the lobby's game list, or in Host settings in the Esc menu, which restarts the match. Walled arenas open into each other and floating ones are joined by bridges. It applies to whichever arena is played.
- **Leaderboard:** the lower right corner shows the top players in every mode, always with your own row, plus the team score in team modes. Tab still shows the full table.
- **Kill streaks** (the host can turn them off): 3 kills in a row without dying gives a **Supply Drop** (+75 armor, full ammo), 5 gives a **Drone Nuke** (aim at a player and press N, or D-pad up on a controller: a drone hunts them down and blows up with a huge blast), 7 calls an **Orbital Strike** (marked blasts land on every enemy two seconds later).
- **Controller buttons:** change them in the Esc menu under **Controller buttons** (Start always opens the menu).
- **Game modes** (the host picks one under Overcharge in the lobby's game list before starting, or in Host settings in the Esc menu during a match, which restarts it): **Free-for-all**; **Gun Game** (every kill moves you to the next weapon, and a kill with the last one, the knife, wins; getting knifed drops you one weapon; there are no weapon or ammo pickups on the map; an announcer calls "Final WEAPON" when someone reaches the last one; the host can make falling off the map drop you a weapon too); **Team Deathmatch** (Red against Blue, no friendly fire, first team to twice the frag limit); **Capture the Flag** (grab the enemy flag and bring it to your own flag while it's home; first to 3 captures); **Zombies** (co-op: survive waves of zombies together; the fallen come back with the next wave, and the match ends when everyone is down).
- **Knife and grenades:** everyone has a knife (8) and starts with 2 grenades (9). Grenades bounce and blow up after about 2 seconds or on hitting an enemy. The host sets **Grenade damage** (50% to 300%) and can turn grenades off with the other weapons.
- **Character:** in the Esc menu under **Character**, pick a color, one of six bodies (Male, Female, Nonbinary, Robot, Alien, Furry; Female has a chest slider) and one of five hats (Cap, Top hat, Beanie, Cowboy hat, Horned helmet). It's saved on your PC and everyone sees it. Every body has the same hitbox. Bots pick a random body and hat.
- **Health bars:** every other player has a health bar over their head (green, yellow, then red as it drops; blue for Overcharge Health over 100).
- **Spawn protection:** players who just spawned can't be hurt for 2 seconds (a blue glow), or until they fire. The host can change it (off to 10 seconds) in Host settings.
- **Bigger arenas:** every arena is twice as wide as before (v2.5.1).
- **Respawn:** anyone can press **Respawn** in the Esc menu to go back to a spawn point when they're stuck (once every 10 seconds; it isn't a death). Leaving past the walls just respawns the player without counting a death. Falling off the map costs a frag (the host can turn this off; never in Gun Game) and respawns the player right away, with no death screen. With **Out-of-bounds damage** in Host settings (0 to 200, 0 is off), players who fall off or get past the walls come back with the health they had minus that amount, and die if none is left.
- **Host lock-on** (off by default; the host turns it on in Host settings in the Esc menu): while the host holds right-click (or LT), the aim locks onto the nearest enemy (the head with the Longshot, which also scopes in), enemies show through walls, and the host's shots go through walls.
- **Aim assist (controllers):** a controller player presses **Ask the host for aim assist** in the Esc menu, and the host approves it (or turns it off) in their Esc menu. The host's **Aim assist strength** setting (25% to 100%) controls how much it slows the aim over an enemy and pulls toward one near the crosshair. The host's own controller is approved right away.

- **Starting a match:** On the Host, pick **Overcharge** and press **Start for everyone**. The Host's launcher runs the match server, and every launcher PC opens the game in its own fullscreen browser window. Anyone in the lobby from a browser (Mac, Linux, another Windows PC) gets a **Play in browser** button instead. The match ends when the Host closes their game window or picks **End game** in the Esc menu. If a launcher can't reach the Host's game port, it shows a page explaining how to fix it instead of a blank window.
- **Rules:** First to 20 frags or 10 minutes, then a new match starts after 12 seconds. Bots fill the match up to 4 players and leave as people join. The host (the player on the Host PC) can change that or remove the bots from the game's Esc menu; the choice is saved as `overchargeBots` in `launcher.json`.
- **Weapons:** 1 Pulse Blaster (start weapon, rapid fire), 2 Scattergun (11 pellets), 3 Havoc Launcher (rockets with splash, rocket jumps), 4 Arc Caster (short-range lightning beam), 5 Lance (long-range rail shot, 100 damage), 6 Ion Repeater (fast bolts with a small splash), 7 Longshot (sniper rifle: hold the right mouse button or LT for the scope; 90 damage, 135 for a headshot). Pickups: health, Overcharge Health (+100, up to 200), armor shards, light and heavy armor, ammo.
- **More weapons** (v2.10.7; the numbers are in `arena/weapons.go` and `arena/arsenal.go`):
  - **Z Sub-machine Gun:** about 30 bullets a second at 8 damage each.
  - **X Bow and Arrow:** 70 damage on a hit, plus a blast that grows with every kill since you last died (1.5 units in radius, +0.6 per kill, up to 8).
  - **C Super Bazooka:** a 9-unit blast for up to 170 damage (180 on a direct hit). It takes 2.5 seconds to reload; you can use other weapons meanwhile.
  - **V Paint Gun:** paints any surface it hits. Enemies touching the paint are poisoned for 12 damage a second, and for 3 seconds after. Your own paint is safe for you and your team, and any kill in the match wipes all of it.
  - **B Ice Gun:** 14 damage, and each hit slows the target's movement and turning by 12% for 10 seconds. Hits stack, down to a quarter of normal speed.
  - **G Laser Rifle:** hold fire to charge and let go to shoot, from 20 damage for a tap to 300 after the full 5 seconds. Switching weapons drops the charge.
- **Controls:** WASD move, Space jump (hold to keep hopping), mouse aim and fire, 1-9, Z, X, C, V, B, G or the wheel to switch weapons, Tab scores, T chat, Esc menu (sensitivity, field of view, volume, invert mouse, fullscreen). Controllers: left stick move, right stick aim, RT/R2 fire, A/Cross jump, LB/RB or Y to switch weapons, View/Share scores, Menu/Options for the menu.
- **Host settings:** the host's Esc menu sets bots, starting weapons, which weapons are in the arena, weapon damage, infinite ammo, respawn delay, starting health and armor, health/armor pickups, run speed (players hold **Shift**, or click the left stick, to run), double jump on or off, and gravity, for everyone (saved as `overchargeRules` in `launcher.json`). **End game** (host only) sends every player out of the match with a message that the host ended the game.
- **Crown:** the player leading the match wears a crown.
- **How it works:** `arena/` holds the Go match server (items, damage, frags, projectiles, bots on a nav graph) and `arena/web/` the [three.js](https://threejs.org/) client (MIT, `arena/web/lib/three-LICENSE.txt`). Each player moves on their own PC with the same movement rules as the server and reports their position 30 times a second; the server decides hits, with lag compensation for hitscan weapons. The Host serves the game on its own port, TCP 27970 (`arenaPort` in `launcher.json`), over HTTP and a WebSocket.
- **Standalone:** `cmd/overcharge` runs the same game without the launcher: `go run ./cmd/overcharge` serves it on port 27970 and opens it in the browser (flags: `-port`, `-bots`, `-frags`, `-minutes`).

## Players outside your network (over the internet)

Remote players run the launcher and pick **Join a party**. On the name screen they open **Not on the same network as the host?** and type the Host's public IP address. The launcher remembers the last address you joined and fills it in next time. They share the lobby and chat with everyone, and **Start for everyone** brings them into the game too. A linked remote Client syncs game files from the Host over TCP 28080, just like a Client on the LAN.

The Host forwards these ports on their router to the Host PC's LAN IP:
- UDP 28999: lobby (required)
- UDP 27015: Team Fortress Classic (required for Team Fortress Classic)
- UDP 27960: Quake III Arena (required for Quake III)
- UDP 28960: Call of Duty 2 / Call of Duty 4 (required for CoD 2 / CoD 4)
- TCP 27970: Overcharge (required for Overcharge)
- TCP 28080: lobby page, Client download, and game-file sync (required for remote Clients to sync game files from the Host; also used by browser players outside your network)

Remote game-file sync uses the same TCP port as the lobby page, so forward TCP 28080 (or the Host's configured `webPort`) in addition to UDP 28999 and the game ports.

## Configuration

`launcher.json` is created next to the .exe on first run. On the Host you can customize game folders (`dir`), start maps, max players, ports, or add new games (any game that accepts a connect-to-IP command line). `{name}` and `{host}` in arguments are replaced with the player's name and the host's IP; `{urlname}` replaces spaces with `_` for Unreal URLs.

Ports used: TCP 28080 (lobby page, Client download, LAN game sync), TCP 27970 (Overcharge), UDP 28999 (lobby), UDP 27015 (Team Fortress Classic), UDP 27960 (Quake III), UDP 28960 (Call of Duty 2 / 4), UDP 2302 (Halo).

## Build

Release builds put the version in the exe names. `-X main.role=ask` builds the one exe that asks Host or Join on start (`-X main.role=host` or `client` still builds a single-role exe):

```bash
V=v1.7.2
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui -s -w -X main.role=ask -X main.version=$V" -o build/LANParty-$V.exe .
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o build/Overcharge-$V.exe ./cmd/overcharge
tools/package-release.sh $V build build/LAN-LAUNCHER-${V^^}.zip
```

`rsrc_windows_amd64.syso` holds the Windows icon and manifest. To regenerate it after changing the PNGs in `winres\` or `launcher.manifest`:
```bash
go run ./tools/winicon -o rsrc_windows_amd64.syso -manifest launcher.manifest -ico icon.ico winres/icon-16.png winres/icon-32.png winres/icon-48.png winres/icon-256.png
```

For local testing on Linux/macOS without opening a browser window:
```bash
LAUNCHER_NO_WINDOW=1 go run -ldflags "-X main.role=host" .
LAUNCHER_NO_WINDOW=1 go run -ldflags "-X main.role=client" .
```
