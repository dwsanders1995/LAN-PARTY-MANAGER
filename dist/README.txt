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
  UDP 27960  Quake III Arena (required for Quake III)
  UDP 7777-7778  Unreal Tournament (required for Unreal Tournament)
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
(Quake III is on Steam and GOG; Unreal Tournament on GOG or the original
CDs). LAN sync hands these files to every launcher on the network, so only
use it with friends who own the games too. The engines below are free.

Quake III Arena: Free-for-all  ->  games\quake3\
  1. Download ioquake3 for Windows: https://ioquake3.org/get-it/
     Unzip it so ioquake3.x86_64.exe sits directly in games\quake3\
  2. Download the Quake III point-release files (pak1-pak8.pk3):
     https://files.ioquake3.org/quake3-latest-pk3s.zip
     and put its baseq3 files in games\quake3\baseq3\
  3. Copy baseq3\pak0.pk3 from your own Quake III (CD, Steam, GOG) into
     games\quake3\baseq3\. If you own it on Steam, the launcher copies it.
  The host plays free-for-all on The Longest Yard (q3dm17), first to 25 frags.

Unreal Tournament: Deathmatch  ->  games\ut\
  1. Download the OldUnreal UT 469 patch, Windows x86 zip:
     https://github.com/OldUnreal/UnrealTournamentPatches/releases
     Unzip it into games\ut\ so you get games\ut\System\UnrealTournament.exe
  2. Copy the Maps, Textures, Sounds and Music folders from your own Unreal
     Tournament into games\ut\. Maps on the CD end in .unr.uz: unpack them
     from games\ut\System with:  ucc decompress ..\Maps\*.uz
     then move the .unr files it makes into games\ut\Maps\
  The host plays deathmatch on Deck16][, first to 25 frags.

Have the Quake III and UT GOTY discs as ISO files? tools\make-bundle.ps1
in the source repository does all of the above for you.

The lobby shows "Ready on this PC" under each game once its files are found,
and a green "Ready" badge next to every player who has the selected game.

USING YOUR OWN COPY OF A GAME
-----------------------------
The launcher looks for games you already have (Steam, GOG and the usual
install folders) when it starts. If a game still says "Not set up on this
PC", press "Locate game folder" under it and pick the folder you installed
it to.

REMOVING SOMEONE FROM THE LOBBY
------------------------------
On the host PC (the launcher everyone else joins), press "Remove" next to a
player's name. They're sent back to the name screen and can rejoin any
time. Players who joined by typing the host's address, and browser
players, can't remove anyone.

CHANGING THINGS
---------------
launcher.json is created next to the .exe on first run. In it you can change
the start map, max players, ports, or add more games (any game that can be
started with a "connect to IP" command line works). {name} is replaced with
the player's name and {host} with the host's IP address ({urlname} is the
name with spaces turned into _). If you used an older version, delete
launcher.json once to get the new game list.

Ports used: TCP 28080 (lobby page & LAN game sync), UDP 28999 (lobby),
UDP 27960 (Quake III), UDP 7777-7778 (Unreal Tournament). "lobbyAddress" in
launcher.json is the remote lobby this PC links to (set from the name screen).
