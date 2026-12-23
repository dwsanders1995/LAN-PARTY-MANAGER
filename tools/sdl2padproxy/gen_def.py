#!/usr/bin/env python3
"""Generate sdl2_proxy.def forwarding every SDL2.dll export to SDL2_real.dll
except the joystick/controller/event hooks implemented in sdl2_proxy.c."""

import os
import re
import subprocess
import sys
import tempfile
import zipfile

HOOKED = {
    "SDL_NumJoysticks",
    "SDL_IsGameController",
    "SDL_GameControllerOpen",
    "SDL_JoystickOpen",
    "SDL_JoystickNameForIndex",
    "SDL_GameControllerNameForIndex",
    "SDL_GameControllerTypeForIndex",
    "SDL_JoystickPathForIndex",
    "SDL_GameControllerPathForIndex",
    "SDL_JoystickGetDeviceInstanceID",
    "SDL_JoystickGetDeviceGUID",
    "SDL_JoystickGetDeviceVendor",
    "SDL_JoystickGetDeviceProduct",
    "SDL_JoystickGetDeviceProductVersion",
    "SDL_JoystickGetDeviceType",
    "SDL_JoystickGetDevicePlayerIndex",
    "SDL_PollEvent",
    "SDL_WaitEvent",
    "SDL_WaitEventTimeout",
    "SDL_PeepEvents",
}

def main():
    if len(sys.argv) != 3:
        sys.exit(f"usage: {sys.argv[0]} <xash3d-zip> <out-def>")
    zip_path, out_def = sys.argv[1], sys.argv[2]

    with tempfile.TemporaryDirectory() as td:
        with zipfile.ZipFile(zip_path, "r") as z:
            z.extract("SDL2.dll", td)
        dll_path = os.path.join(td, "SDL2.dll")
        out = subprocess.check_output(
            ["i686-w64-mingw32-objdump", "-p", dll_path],
            text=True,
            errors="ignore",
        )

    exports = []
    in_table = False
    for line in out.splitlines():
        if "[Ordinal/Name Pointer] Table" in line:
            in_table = True
            continue
        if in_table:
            if not line.strip():
                if exports:
                    break
                continue
            m = re.search(r"\[\s*\d+\]\s+\+base\[\s*\d+\]\s+[0-9a-fA-F]+\s+(\S+)", line)
            if m:
                exports.append(m.group(1))

    if len(exports) < 500:
        sys.exit(f"expected >500 SDL2.dll exports, parsed {len(exports)}")

    missing_hooks = HOOKED - set(exports)
    if missing_hooks:
        sys.exit(f"hooked symbols missing from SDL2.dll: {sorted(missing_hooks)}")

    with open(out_def, "w", encoding="utf-8", newline="\n") as f:
        f.write("LIBRARY SDL2.dll\n")
        f.write("EXPORTS\n")
        for sym in exports:
            if sym in HOOKED:
                f.write(f"    {sym}\n")
            else:
                f.write(f"    {sym}=SDL2_real.{sym}\n")

    print(f"Wrote {out_def}: {len(exports)} exports ({len(HOOKED)} hooked, {len(exports) - len(HOOKED)} forwarded)")

if __name__ == "__main__":
    main()
