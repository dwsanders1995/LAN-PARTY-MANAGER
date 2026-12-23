#!/usr/bin/env bash
# Builds the release folder layout and zip:
#
#   LAN LAUNCHER V1.6.1/
#     README.txt
#     LAUNCHER/   LANParty-<version>.exe (host and client), Overcharge-<version>.exe
#     GAMES/      one folder per game, each with a note saying what goes in it
#
# Usage: tools/package-release.sh <version> <folder with the exes> <output zip>
set -euo pipefail
version="$1"; bin="$2"; out="$3"
name="LAN LAUNCHER ${version^^}"
work="$(mktemp -d)"
root="$work/$name"
mkdir -p "$root/LAUNCHER" "$root/GAMES"
cp "$bin/LANParty-$version.exe" "$root/LAUNCHER/"
[ -f "$bin/Overcharge-$version.exe" ] && cp "$bin/Overcharge-$version.exe" "$root/LAUNCHER/"
here="$(cd "$(dirname "$0")/.." && pwd)"
sed -e "s/{VERSION}/${version^^}/g" -e "s/{VERSION_LOWER}/${version}/g" "$here/dist/README.txt" | sed 's/$/\r/' > "$root/README.txt"

note() { # folder, game, what goes in it
  printf 'Put %s in this folder.\r\n\r\n%s\r\n\r\nThe launcher checks this folder on its own every 15 seconds, or press "Scan and verify" in the lobby.\r\n' "$2" "$3" > "$root/GAMES/$1/PUT_GAME_HERE.txt"
}
for d in BURNOUT_3 COD_2 COD_4 DIABLO_2 GOLF_WITH_FRIENDS HALO NFSU2 QUAKE_3 TEAM_FORTRESS_CLASSIC TWISTED_METAL_BLACK; do mkdir -p "$root/GAMES/$d"; done
note BURNOUT_3 "Burnout 3: Takedown" "An emulator (PCSX2: pcsx2-qt.exe) and your own disc image (.iso or .chd). The launcher opens the emulator with the disc image it finds here."
note COD_2 "Call of Duty 2" "Your Call of Duty 2 install folder, with CoD2MP_s.exe (it can be in a subfolder)."
note COD_4 "Call of Duty 4: Modern Warfare" "COD_4.zip (unpacked automatically the first time the game starts or is joined), or your Call of Duty 4 install folder, with iw3mp.exe (it can be in a subfolder)."
note DIABLO_2 "Diablo II" "Your Diablo II install folder, with Game.exe or Diablo II.exe."
note GOLF_WITH_FRIENDS "Golf With Your Friends" "Your Golf With Your Friends install folder, with Golf With Your Friends.exe."
note TEAM_FORTRESS_CLASSIC "Team Fortress Classic" "Half-Life.zip or a Half-Life install with Team Fortress Classic (hl.exe and the tfc folder). Steam-free Xash3D is bundled and prepared automatically when launching."
note HALO "Halo: Combat Evolved" "Halo.zip (unpacked automatically the first time the game starts or is joined), or your Halo PC or Halo Custom Edition install folder, with halo.exe or haloce.exe."
note NFSU2 "Need for Speed: Underground 2" "Your Need for Speed Underground 2 install folder, with speed2.exe."
note QUAKE_3 "Quake III Arena" "quake3.zip (unpacked automatically the first time the game starts), or ioquake3.x86_64.exe (or quake3.exe) and the baseq3 folder with pak0.pk3."
note TWISTED_METAL_BLACK "Twisted Metal: Black" "An emulator (PCSX2: pcsx2-qt.exe) and your own disc image (.iso or .chd). The launcher opens the emulator with the disc image it finds here."

rm -f "$out"
out_abs="$(cd "$(dirname "$out")" && pwd)/$(basename "$out")"
(cd "$work" && zip -qr -X "$out_abs" "$name")
rm -rf "$work"
echo "wrote $out"
