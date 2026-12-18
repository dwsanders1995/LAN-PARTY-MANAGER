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

PLAYERS WITHOUT WINDOWS (Mac, Linux, phones)
--------------------------------------------
They can join the lobby from a web browser. The bottom of the lobby window
shows the address, something like http://192.168.1.20:28080. Browser players
can chat and see the lobby; the games themselves run on Windows launcher PCs.

SETTING UP THE GAMES (do this once, then copy this whole folder to every PC)
---------------------------------------------------------------------------
The game data files are commercial, so each player needs their own copy
(Quake and Quake II are both cheap on Steam and GOG). The engines below
are free and open source.

Quake II: Free-for-all  ->  games\quake2\
  1. Download Yamagi Quake II for Windows (64-bit): https://www.yamagi.org/quake2/
     Unzip it so yquake2.exe sits directly in games\quake2\
  2. Copy the "baseq2" folder from your own Quake II install into games\quake2\
     (Steam: ...\steamapps\common\Quake 2\baseq2 - the original game's
      folder, not the "rerelease" one)

Team Fortress: 2fort CTF  ->  games\quake\
  1. Download the ezQuake client for Windows: https://www.ezquake.com/
     Put ezquake.exe in games\quake\
  2. Download the MVDSV server for Windows: https://github.com/QW-Group/mvdsv/releases
     Put mvdsv.exe in games\quake\  (only the host needs it, but it's simplest
     to have it everywhere)
  3. Copy the "id1" folder (pak0.pak and pak1.pak) from your own Quake install
     into games\quake\
  4. Put the Team Fortress mod in games\quake\fortress\ - it needs
     qwprogs.dat and maps\2fort5.bsp. The server always plays capture the
     flag on 2fort5 (30-minute rounds, then 2fort5 again).

The lobby shows "Ready on this PC" under each game once its files are found.

CHANGING THINGS
---------------
launcher.json is created next to the .exe on first run. In it you can change
the start map, max players, ports, or add more games (any game that can be
started with a "connect to IP" command line works). {name} is replaced with
the player's name and {host} with the host's IP address.

Ports used: TCP 28080 (lobby page), UDP 28999 (finding other launchers),
UDP 27910 (Quake II), UDP 27500 (QuakeWorld).
