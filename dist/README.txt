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

LOBBY LAYOUT
------------
The games are a list in the middle. The host's Start button stays at the
top center of the window. Panels can be resized and minimized; press
"Default view" at the top to put them all back.

OVERCHARGE
----------
Seven arenas: Starfall, Foundry, Dustworks, Topside, Concourse,
Backrooms and Test Chamber. Every match starts with a 20-second arena vote (also in the break after a match);
the host can start right away or pick the arena in the Esc menu.
Map size (host picks under Overcharge in the lobby, or in the Esc menu):
Small is one arena, Medium joins 4 copies, Large joins 8.
A leaderboard sits in the lower right corner in every mode.
Weapons: 1 Pulse Blaster, 2 Scattergun, 3 Havoc Launcher, 4 Arc Caster,
5 Lance, 6 Ion Repeater, 7 Longshot (hold right mouse or LT to scope).
Z Sub-machine Gun, X Bow and Arrow (blast grows with each kill), C Super
Bazooka (slow reload), V Paint Gun (paint poisons enemies; any kill wipes it),
B Ice Gun (slows, and hits stack), G Laser Rifle (hold to charge, let go to fire).
Kill streaks (host can turn off): 3 Supply Drop, 5 Drone Nuke,
7 Orbital Strike. Controller buttons can be changed in the Esc menu.
Game modes (host picks under Overcharge in the lobby, or in the Esc menu): Free-for-all, Gun Game, Team Deathmatch,
Capture the Flag and Zombies (co-op waves). Everyone has a knife (8) and
grenades (9); the host sets grenade damage. 5 kills in a row gives a Drone
Nuke: aim at a player and press N (D-pad up on a controller).
Health bars over every player's head.
Spawn protection: 2 seconds by default, the host can change it.
Character (Esc menu): pick a color, one of six bodies and one of five hats.
Respawn in the Esc menu if you're stuck. Going past the walls respawns you
for free; falling off the map costs a frag and respawns you right away.
The host can set out-of-bounds damage, and make falls drop a weapon in
Gun Game (Host settings in the Esc menu).
Host lock-on (off by default, Host settings in the Esc menu): the host
holds right-click to lock on, see and shoot through walls.
Aim assist: controller players ask for it in the Esc menu and the host
approves it there; the host sets its strength in Host settings.
Joining over the internet: the launcher remembers the last host address.

FIRST RUN: Windows will ask about the firewall. Tick "Private networks" and
press Allow, for the launcher and for each game.

Ports: TCP 28080 (lobby), UDP 28999 (lobby), TCP 27970 (Overcharge),
UDP 27960 (Quake III), and each game's own ports.
