LAN PARTY LAUNCHER
==================

Double-click LANPartyLauncher.exe, type your name, and you're in the lobby.
Everyone on the same network who opens the launcher shows up in the same lobby.
Pick a game and press "Start for everyone": your PC hosts, and every other
launcher PC in the lobby starts the game and connects to you automatically.
If someone was busy, they can press "Join" next to the host's name later.

FIRST RUN: Windows will ask about the firewall. Tick "Private networks" and
press Allow, for the launcher and for each game. Without that, other PCs
can't see you.

ADDING FRIENDS ON THE LAN (NO USB STICKS NEEDED)
------------------------------------------------
Only one PC needs the game files set up first. Once that host PC is running
LANPartyLauncher.exe, the bottom of the lobby window shows its address
(something like http://192.168.1.20:28080).

1. Friends open http://<host-ip>:28080 in their web browser and click
   "Download LANPartyLauncher.exe".
2. They put LANPartyLauncher.exe in its own folder and double-click it
   (Windows SmartScreen may ask "More info -> Run anyway" on first run).
3. The launcher automatically finds the host on the LAN, downloads any missing
   game files into its games\ folder with SHA-256 verification, and flips their
   player badge from "Syncing" to "Ready" once finished.

PLAYERS WITHOUT WINDOWS (Mac, Linux, phones)
--------------------------------------------
They can join the lobby from a web browser at http://<host-ip>:28080. Browser
players can chat and see the lobby; the games themselves run on Windows
launcher PCs.

PLAYERS OUTSIDE YOUR NETWORK (over the internet)
------------------------------------------------
Remote players need this same folder (launcher plus game files). On the
name screen they open "Not on the same network as the host?" and type the
host's public IP address (google "what is my IP" on the host PC to find it).
They then share the lobby and chat with everyone, and "Start for everyone"
brings them into the game too.

The host forwards these ports on their router to the host PC's LAN IP:
  UDP 28999  lobby (required)
  UDP 27910  Quake II (required for Quake II)
  UDP 27500  Team Fortress (required for Team Fortress)
  TCP 28080  lobby web page (optional: only for browser players outside
             your network; anyone with the address can open the lobby page)
Remote players don't need to forward anything.

Things to know:
- The PC with the forwarded ports must be the one that presses "Start for
  everyone". Remote players can't reach a game hosted by another LAN PC.
- Give the host PC a fixed LAN IP (a DHCP reservation in the router) so the
  port forwarding keeps pointing at it.
- If Windows asked about the firewall, the launcher and games must be
  allowed on the network type you're using.

SETTING UP THE GAMES (do this once on the host PC; other LAN PCs auto-sync)
---------------------------------------------------------------------------
The game data files are commercial, so each player needs their own copy
(Quake and Quake II are both cheap on Steam and GOG). The engines below
are free and open source.

Quake II: Free-for-all  ->  games\quake2\
  1. Download Yamagi Quake II for Windows (64-bit): https://www.yamagi.org/quake2/
     Unzip it so yquake2.exe sits directly in games\quake2\
  2. If you own Quake II on Steam, you're done: the launcher finds it and
     copies the game files into games\quake2\baseq2 the first time it runs.
     Otherwise copy the "baseq2" folder from your own copy (GOG, CD) there.

Team Fortress: 2fort CTF  ->  games\quake\
  1. Download the ezQuake client for Windows: https://www.ezquake.com/
     Put ezquake.exe in games\quake\
  2. Download the MVDSV server for Windows: https://github.com/QW-Group/mvdsv/releases
     Put mvdsv.exe in games\quake\  (only the host needs it, but it's simplest
     to have it everywhere)
  3. If you own Quake on Steam, the launcher copies id1\pak0.pak and pak1.pak
     from it automatically. Otherwise copy the "id1" folder from your own copy
     into games\quake\
  4. Put the Team Fortress mod in games\quake\fortress\ - it needs
     qwprogs.dat and maps\2fort5.bsp. The server always plays capture the
     flag on 2fort5 (30-minute rounds, then 2fort5 again).

The lobby shows "Ready on this PC" under each game once its files are found,
and a green "Ready" badge next to every player who has the selected game.

CHANGING THINGS
---------------
launcher.json is created next to the .exe on first run. In it you can change
the start map, max players, ports, or add more games (any game that can be
started with a "connect to IP" command line works). {name} is replaced with
the player's name and {host} with the host's IP address.

Ports used: TCP 28080 (lobby page & LAN game sync), UDP 28999 (lobby),
UDP 27910 (Quake II), UDP 27500 (Team Fortress). "lobbyAddress" in
launcher.json is the remote lobby this PC links to (set from the name screen).
