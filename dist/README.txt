LAN LAUNCHER {VERSION}
======================

WHAT'S IN THIS FOLDER
---------------------
LAUNCHER\   LANParty-{VERSION_LOWER}.exe   - the launcher, for the host and everyone else.
                 When it starts, pick "Host a party" or "Join a party".
            Overcharge-{VERSION_LOWER}.exe - the built-in arena shooter on its own (optional)
GAMES\      one folder per game. Put each game's files in its folder:
            BURNOUT_3, COD_2, COD_4, DIABLO_2, GOLF_WITH_FRIENDS, HALO,
            NFSU2, QUAKE_3, TEAM_FORTRESS_CLASSIC, TWISTED_METAL_BLACK. Each folder has a note saying what goes in it.

Keep LAUNCHER and GAMES side by side: the launcher looks for its games in
the GAMES folder next to the LAUNCHER folder.

HOST (ONE PC)
-------------
1. Open LAUNCHER, double-click the LANParty exe and pick "Host a party".
   Type your name. (It remembers your pick; you can change it each time
   you open the launcher.)
2. The top right of the lobby shows the local and public addresses clients
   connect to, each with a Copy button. Send it to anyone outside your network.
3. "Pick a game" at the bottom shows every game and whether it was found in
   its GAMES folder. The launcher checks on its own every 15 seconds; press
   "Scan and verify" to check right away.
4. Pick a game and press "Start for everyone".

EVERYONE ELSE
-------------
Run the LANParty exe and pick "Join a party" (or open
http://<host-ip>:28080 in a browser and download it). It finds the host on the LAN and copies the host's games into
its own GAMES folder.

UP TO 4 PLAYERS ON ONE PC
-------------------------
Plug in Xbox or PlayStation controllers. In the lobby, each extra player
presses Start (Menu / Options) on their controller and types a name; that
name stays tied to that controller. Overcharge then plays in split screen,
one view per player. Controllers also move around the launcher's menus.

SCOREBOARD
----------
Overcharge winners are added automatically. For other games, the host picks
the winner under Scoreboard and presses "Record win".

MUSIC
-----
The host can share a Spotify playlist from the Music card, and everyone gets
a player. For song requests (Spotify Premium), the host opens
"Host: set up Spotify" and follows the three steps there. Players request
songs, vote to skip, and see who requested what is playing.

Players on other PCs hear whatever the host's Spotify app plays: the host's
launcher streams Spotify's sound to them (Windows 10 version 2004 or later
on the host PC; only Spotify's sound, not games or Discord). Each player
has their own volume slider and Mute button. No Spotify login needed.

FIRST RUN: Windows will ask about the firewall. Tick "Private networks" and
press Allow, for the launcher and for each game.

Ports: TCP 28080 (lobby), UDP 28999 (lobby), TCP 27970 (Overcharge),
UDP 27960 (Quake III), and each game's own ports.
