<#
.SYNOPSIS
  Builds a ready-to-play LAN Party Launcher folder and zip from your own
  Quake III Arena and Unreal Tournament GOTY disc images.

.DESCRIPTION
  - Builds LANPartyLauncher.exe (needs Go).
  - Downloads the free engines: ioquake3, the Quake III point-release files
    (pak1-pak8.pk3) and the OldUnreal UT 469 patch.
  - Copies the game data off your ISOs and unpacks the UT maps.
  - Writes bundle\LANPartyLauncher\ and bundle\LANPartyLauncher.zip.

  The game data is commercial. The bundle is git-ignored and must never be
  committed. Only copy it to PCs whose owners have their own copies.
#>
param(
    [string]$Quake3Iso = (Join-Path $PSScriptRoot '..\..\QUAKE III\QUAKE III.iso'),
    [string]$UTIso = (Join-Path $PSScriptRoot '..\..\UNREAL TORN\UNREAL.iso'),
    [string]$Out = (Join-Path $PSScriptRoot '..\bundle'),
    [switch]$NoZip
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
Add-Type -AssemblyName System.IO.Compression.FileSystem

$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$Out = [IO.Path]::GetFullPath($Out)
$pkg = Join-Path $Out 'LANPartyLauncher'
$cache = Join-Path $Out 'downloads'

$downloads = @{
    'ioq3-Windows.zip'                      = 'https://files.ioquake3.org/Windows.zip'
    'quake3-latest-pk3s.zip'                = 'https://files.ioquake3.org/quake3-latest-pk3s.zip'
    'OldUnreal-UTPatch469f-Windows-x86.zip' = 'https://github.com/OldUnreal/UnrealTournamentPatches/releases/download/v469f-rc7/OldUnreal-UTPatch469f-Windows-x86.zip'
}

function Write-Step($msg) { Write-Host "==> $msg" -ForegroundColor Cyan }

function Get-Download($name) {
    $file = Join-Path $cache $name
    if (-not (Test-Path $file)) {
        Write-Step "Downloading $name"
        Invoke-WebRequest $downloads[$name] -OutFile "$file.part" -UseBasicParsing
        Move-Item "$file.part" $file
    }
    return $file
}

# Unzips a zip into $dest, dropping the first $strip folder levels and
# overwriting what is there. $filter picks entries by their stripped path.
function Expand-ZipInto($zip, $dest, [int]$strip = 0, [scriptblock]$filter = { $true }) {
    $a = [IO.Compression.ZipFile]::OpenRead($zip)
    try {
        foreach ($e in $a.Entries) {
            if ($e.FullName.EndsWith('/')) { continue }
            $parts = $e.FullName -split '/'
            if ($parts.Count -le $strip) { continue }
            $rel = ($parts[$strip..($parts.Count - 1)]) -join '\'
            if (-not (& $filter $rel)) { continue }
            $target = Join-Path $dest $rel
            New-Item -ItemType Directory -Force (Split-Path $target) | Out-Null
            [IO.Compression.ZipFileExtensions]::ExtractToFile($e, $target, $true)
        }
    } finally { $a.Dispose() }
}

function Mount-Iso($iso) {
    $img = Mount-DiskImage -ImagePath $iso -Access ReadOnly -PassThru
    $letter = ($img | Get-Volume).DriveLetter
    if (-not $letter) { throw "Could not mount $iso" }
    return "${letter}:\"
}

function Copy-Files($from, $to, [string[]]$include = @('*')) {
    New-Item -ItemType Directory -Force $to | Out-Null
    Get-ChildItem -Path (Join-Path $from '*') -File -Include $include | ForEach-Object {
        $target = Join-Path $to $_.Name
        Copy-Item -LiteralPath $_.FullName -Destination $target -Force
        # Files off a CD come over read-only; patches need to overwrite them.
        (Get-Item -LiteralPath $target).IsReadOnly = $false
    }
}

foreach ($iso in $Quake3Iso, $UTIso) {
    if (-not (Test-Path -LiteralPath $iso)) { throw "Disc image not found: $iso" }
}
$Quake3Iso = (Resolve-Path -LiteralPath $Quake3Iso).Path
$UTIso = (Resolve-Path -LiteralPath $UTIso).Path

# Start clean so nothing from an earlier run (settings, logs) is left behind.
if (Test-Path $pkg) { Remove-Item -LiteralPath $pkg -Recurse -Force }
New-Item -ItemType Directory -Force $pkg, $cache | Out-Null

# --- Launcher -------------------------------------------------------------
Write-Step 'Building LANPartyLauncher.exe'
Push-Location $repo
try {
    $env:GOOS = 'windows'; $env:GOARCH = 'amd64'
    go build -trimpath -ldflags '-H windowsgui -s -w' -o (Join-Path $pkg 'LANPartyLauncher.exe') .
    if ($LASTEXITCODE -ne 0) { throw 'go build failed' }
} finally { Pop-Location }
Copy-Item (Join-Path $repo 'dist\README.txt') $pkg -Force
# A fresh launcher.json is written on first run with the current game list.
Remove-Item (Join-Path $pkg 'launcher.json') -ErrorAction SilentlyContinue

# --- Quake III ------------------------------------------------------------
$q3 = Join-Path $pkg 'games\quake3'
Write-Step 'Quake III: ioquake3 engine'
Expand-ZipInto (Get-Download 'ioq3-Windows.zip') $q3 1
$drive = Mount-Iso $Quake3Iso
try {
    Write-Step "Quake III: copying pak0.pk3 from $drive"
    $pak0 = Join-Path $drive 'Quake3\baseq3\pak0.pk3'
    if (-not (Test-Path $pak0)) { throw "No Quake3\baseq3\pak0.pk3 on $Quake3Iso" }
    Copy-Files (Split-Path $pak0) (Join-Path $q3 'baseq3') 'pak0.pk3'
} finally { Dismount-DiskImage -ImagePath $Quake3Iso | Out-Null }
Write-Step 'Quake III: point-release files (pak1-pak8)'
Expand-ZipInto (Get-Download 'quake3-latest-pk3s.zip') $q3 1

# --- Unreal Tournament ----------------------------------------------------
$ut = Join-Path $pkg 'games\ut'
$drive = Mount-Iso $UTIso
try {
    Write-Step "Unreal Tournament: copying game files from $drive"
    if (-not (Test-Path (Join-Path $drive 'System\Botpack.u'))) { throw "$UTIso does not look like Unreal Tournament disc 1" }
    # English only: skip the French, Italian and Spanish files (.frt, .itt, .est).
    # The disc's .ini files are left out too: they pick the old software
    # renderer, and the patch brings fresh defaults.
    Copy-Files (Join-Path $drive 'System') (Join-Path $ut 'System') '*.u', '*.int', '*.dll', '*.exe', '*.bmp'
    Copy-Files (Join-Path $drive 'Help') (Join-Path $ut 'Help')
    if (Test-Path (Join-Path $drive 'System400')) { Copy-Files (Join-Path $drive 'System400') (Join-Path $ut 'System') }
    Copy-Files (Join-Path $drive 'Maps') (Join-Path $ut 'Maps')
    Copy-Files (Join-Path $drive 'Textures') (Join-Path $ut 'Textures')
    Copy-Files (Join-Path $drive 'Sounds') (Join-Path $ut 'Sounds') '*.uax'
    Copy-Files (Join-Path $drive 'Music') (Join-Path $ut 'Music')
} finally { Dismount-DiskImage -ImagePath $UTIso | Out-Null }

Write-Step 'Unreal Tournament: OldUnreal 469 patch'
Expand-ZipInto (Get-Download 'OldUnreal-UTPatch469f-Windows-x86.zip') $ut 0 { param($r) $r -like 'System\*' -or $r -like 'Textures\*' -or $r -like 'Maps\*' -or $r -like 'Music\*' -or $r -like 'Sounds\*' -or $r -like 'Help\*' -or $r -like 'Web\*' }

Write-Step 'Unreal Tournament: unpacking maps'
$sys = Join-Path $ut 'System'
$maps = Join-Path $ut 'Maps'
Get-ChildItem $maps -Filter *.uz | ForEach-Object {
    $unr = $_.Name.Substring(0, $_.Name.Length - 3)
    if (-not (Test-Path -LiteralPath (Join-Path $maps $unr))) {
        Push-Location $sys
        try {
            & (Join-Path $sys 'UCC.exe') decompress "..\Maps\$($_.Name)" -nohomedir | Out-Null
        } finally { Pop-Location }
        $made = Join-Path $sys $unr
        if (-not (Test-Path -LiteralPath $made)) { throw "Could not unpack $($_.Name)" }
        Move-Item -LiteralPath $made (Join-Path $maps $unr) -Force
    }
    Remove-Item -LiteralPath $_.FullName
}

# First run settings: skip the video-driver question and the intro, and
# start in a window-friendly resolution that every PC can do.
# (UCC may already have written UnrealTournament.ini while unpacking maps.)
$ini = Join-Path $sys 'UnrealTournament.ini'
if (-not (Test-Path $ini)) { Copy-Item (Join-Path $sys 'Default.ini') $ini }
$text = [IO.File]::ReadAllText($ini) -replace '(?m)^FirstRun=\d*', 'FirstRun=469'
[IO.File]::WriteAllText($ini, $text)

# --- Zip ------------------------------------------------------------------
if (-not $NoZip) {
    $zip = Join-Path $Out 'LANPartyLauncher.zip'
    Write-Step "Zipping to $zip"
    Remove-Item $zip -ErrorAction SilentlyContinue
    [IO.Compression.ZipFile]::CreateFromDirectory($pkg, $zip, [IO.Compression.CompressionLevel]::Optimal, $true)
}

$size = [math]::Round(((Get-ChildItem $pkg -Recurse -File | Measure-Object Length -Sum).Sum) / 1MB)
Write-Step "Done: $pkg ($size MB)"
Write-Host 'Only copy this to PCs whose owners have their own Quake III and Unreal Tournament.' -ForegroundColor Yellow
