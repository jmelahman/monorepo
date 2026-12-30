<#
.SYNOPSIS
Builds Veloverse for Windows on the self-hosted runner (.ai/windows-build.md).

.DESCRIPTION
-Mode compile builds the game module (Win64 Development) straight from the checkout; it needs
only the engine and Visual Studio, no Content.

-Mode package mirrors Content from the host's read-only virtiofs share ($env:CONTENT_SHARE,
default V:\) into $env:VELOVERSE_WORK\Veloverse\Content (default C:\veloverse; later runs copy
changes only), or pulls it from R2 when R2_ENV names a credentials file, or else uses the Content
already there. It then lays this checkout's Source, Config, .uproject, cursors, icon font
and loose audio/chart data over it the way package_snapshot.sh does, then BuildCookRun -platform=Win64 archives
the game to $env:VELOVERSE_WORK\out\<version>\Windows, the folder steam-release\make_depot.py takes.

Runner environment (the runner's .env file or the machine's environment):
  UE_ROOT         the engine, holding Engine\Build\BatchFiles (default C:\Program Files\Epic Games\UE_5.8)
  VELOVERSE_WORK  the persistent workspace (default C:\veloverse)
  CONTENT_SHARE   the host's Content, mounted read-only (default V:\)
  R2_ENV          the R2 credentials file, KEY=VALUE lines as r2_sync.sh reads them
                  (default %USERPROFILE%\.config\opencycle\r2.env). Use a read-only key.
#>
param(
	[ValidateSet('compile', 'package')] [string] $Mode = 'compile',
	[string] $Version = 'dev'
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$Repo = (Resolve-Path "$PSScriptRoot\..\..").Path # the veloverse folder of the checkout
$UeRoot = if ($env:UE_ROOT) { $env:UE_ROOT } else { 'C:\Program Files\Epic Games\UE_5.8' }
$Work = if ($env:VELOVERSE_WORK) { $env:VELOVERSE_WORK } else { 'C:\veloverse' }
$Batch = Join-Path $UeRoot 'Engine\Build\BatchFiles'
if (-not (Test-Path "$Batch\RunUAT.bat")) { throw "no engine at $UeRoot; set UE_ROOT" }
# A tag arrives as v0.9.0 (veloverse/v0.9.0 in the monorepo); the folders want 0.9.0.
$Version = $Version -replace '^(.*/)?v(?=\d)', '' -replace '[^0-9A-Za-z._-]', '-'

function Invoke-Checked([string] $What, [scriptblock] $Block) {
	Write-Host "== $What"
	# Native tools report progress on stderr, which Windows PowerShell 5.1 can raise as a
	# terminating error under Stop. Judge them by their exit code alone.
	$ErrorActionPreference = 'Continue'
	& $Block
	if ($LASTEXITCODE -ne 0) { throw "$What failed with exit code $LASTEXITCODE" }
}

# -NoUBA: as the runner's account (NETWORK SERVICE), which can't list the user profile that the
# launcher installs the engine under, the build accelerator sees no engine headers
# ("Cannot open include file: 'EngineSharedPCH.h'"). Plain MSVC finds them (tested 5 Dec).
if ($Mode -eq 'compile') {
	Invoke-Checked 'compile Veloverse Win64 Development' {
		& "$Batch\Build.bat" Veloverse Win64 Development "-Project=$Repo\Veloverse\Veloverse.uproject" -WaitMutex -NoHotReload -NoUBA
	}
	exit 0
}

# ---- package ---------------------------------------------------------------------------------
$Proj = Join-Path $Work 'Veloverse'
$Out = Join-Path $Work "out\$Version"
New-Item -ItemType Directory -Force -Path $Proj, (Join-Path $Work 'ddc') | Out-Null

# The host's share comes first: R2 was retired on 5 Dec. robocopy /MIR copies only changed files and
# drops ones deleted on the host; the overlay below puts the checkout's files back.
$share = if ($env:CONTENT_SHARE) { $env:CONTENT_SHARE } else { 'V:\' }
$envFile = if ($env:R2_ENV) { $env:R2_ENV } else { Join-Path $HOME '.config\opencycle\r2.env' }
if (Test-Path (Join-Path $share 'World')) {
	Write-Host "== mirror Content from $share"
	robocopy $share "$Proj\Content" /MIR /MT:16 /R:2 /W:5 /NJH /NFL /NDL /NP
	if ($LASTEXITCODE -ge 8) { throw "robocopy Content from $share failed with $LASTEXITCODE" }
	$global:LASTEXITCODE = 0
} elseif (Test-Path $envFile) {
	# R2 -> the workspace. rclone reads the remote from the environment, so the key never reaches a
	# config file or the log.
	$r2 = @{}
	foreach ($line in Get-Content $envFile) {
		if ($line -match '^\s*(?:export\s+)?([A-Z0-9_]+)=(.*)$') { $r2[$Matches[1]] = $Matches[2].Trim().Trim('"', "'") }
	}
	foreach ($k in 'R2_ACCOUNT_ID', 'R2_ACCESS_KEY_ID', 'R2_SECRET_ACCESS_KEY', 'R2_BUCKET') {
		if (-not $r2.ContainsKey($k)) { throw "$envFile has no $k" }
	}
	$env:RCLONE_CONFIG_R2_TYPE = 's3'
	$env:RCLONE_CONFIG_R2_PROVIDER = 'Cloudflare'
	$env:RCLONE_CONFIG_R2_ACCESS_KEY_ID = $r2['R2_ACCESS_KEY_ID']
	$env:RCLONE_CONFIG_R2_SECRET_ACCESS_KEY = $r2['R2_SECRET_ACCESS_KEY']
	$env:RCLONE_CONFIG_R2_ENDPOINT = "https://$($r2['R2_ACCOUNT_ID']).r2.cloudflarestorage.com"
	$env:RCLONE_CONFIG_R2_NO_CHECK_BUCKET = 'true'
	$remote = "r2:$($r2['R2_BUCKET'])/ue/Veloverse"
	$r2 = $null
	Invoke-Checked 'pull Content from R2' {
		rclone copy $remote $Proj --fast-list --transfers 32 --multi-thread-streams 8 `
			--filter '- /Intermediate/**' --filter '- /Saved/**' --filter '- /DerivedDataCache/**' `
			--filter '- /Source/**' --filter '- /Config/**' --filter '- *.log' `
			--stats 1m --stats-one-line -v
	}
	Remove-Item Env:RCLONE_CONFIG_R2_ACCESS_KEY_ID, Env:RCLONE_CONFIG_R2_SECRET_ACCESS_KEY
} elseif (Test-Path "$Proj\Content") {
	Write-Host "== skipping R2 pull (no $envFile; using local $Proj\Content)"
} else {
	throw "no Content share at $share, no R2 credentials at $envFile and no local Content at $Proj\Content"
}

# The checkout over it. /MIR on Source so a file deleted in git leaves the build too.
Write-Host '== overlay the checkout'
robocopy "$Repo\Veloverse\Source" "$Proj\Source" /MIR /NJH /NJS /NFL /NDL /NP | Out-Null
if ($LASTEXITCODE -ge 8) { throw "robocopy Source failed with $LASTEXITCODE" }
New-Item -ItemType Directory -Force -Path "$Proj\Config", "$Proj\Content\Menu\Cursors", "$Proj\Content\Menu\Kit", "$Proj\Content\Audio", "$Proj\Content\Charts", "$Proj\Build\Windows" | Out-Null
# The game exe's icon, which Unreal reads from Build\Windows (scripts/make_icons.sh).
Copy-Item -Force "$Repo\Veloverse\Build\Windows\Application.ico" "$Proj\Build\Windows\"
Copy-Item -Force "$Repo\Veloverse\Config\*.ini" "$Proj\Config\"
Copy-Item -Force "$Repo\Veloverse\Veloverse.uproject" "$Proj\"
Copy-Item -Force "$Repo\Veloverse\Cursors\*.png" "$Proj\Content\Menu\Cursors\"
Copy-Item -Force "$Repo\Veloverse\Kit\*.jpg" "$Proj\Content\Menu\Kit\"
Copy-Item -Force "$Repo\Veloverse\Fonts\Lucide.ttf", "$Repo\Veloverse\Fonts\Lucide-LICENSE.txt" "$Proj\Content\Menu\"
Copy-Item -Force "$Repo\Veloverse\Content\Audio\*" "$Proj\Content\Audio\"
$Charts = @(Get-ChildItem -File -Filter '*.chart.json' "$Repo\Veloverse\Content\Charts")
if (!$Charts.Count) { throw 'no checkout charts' }
$Charts | Copy-Item -Force -Destination "$Proj\Content\Charts"
# The last start-screen song stays in the host Content for older checkouts; nothing here loads it.
Remove-Item -Force -ErrorAction SilentlyContinue "$Proj\Content\Audio\menu_main.wav"
$global:LASTEXITCODE = 0

# Refuse a missing, unstamped or tampered sound_field.bin (vm_package.sh also checks the host
# world_gen/ride_hub input hashes before starting the VM).
$SoundField = Join-Path $Proj 'Content\Audio\sound_field.bin'
$SoundStamp = Join-Path $Proj 'Content\Audio\sound_field.stamp.json'
$SoundFix = 'nix develop -c python3 scripts/make_sound_field.py'
if (-not (Test-Path -LiteralPath $SoundField -PathType Leaf)) {
	throw "sound_field.bin is older than the world data ($SoundField is missing): run ``$SoundFix`` from veloverse/"
}
if (-not (Test-Path -LiteralPath $SoundStamp -PathType Leaf)) {
	throw "sound_field.bin is older than the world data (missing input hash stamp $SoundStamp): run ``$SoundFix`` from veloverse/"
}
try {
	$StampData = Get-Content -LiteralPath $SoundStamp -Raw | ConvertFrom-Json
	$StampVersion = $StampData.version
	$StampFieldHash = [string]$StampData.field_sha256
	$StampInputs = $StampData.inputs
} catch {
	throw "sound_field.bin is older than the world data (unreadable stamp $SoundStamp): run ``$SoundFix`` from veloverse/"
}
if ($StampVersion -ne 1 -or -not $StampInputs) {
	throw "sound_field.bin is older than the world data (unreadable stamp $SoundStamp): run ``$SoundFix`` from veloverse/"
}
$FieldHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $SoundField).Hash.ToLowerInvariant()
if ($StampFieldHash.ToLowerInvariant() -ne $FieldHash) {
	throw "sound_field.bin is older than the world data (sound_field.bin does not match its stamp): run ``$SoundFix`` from veloverse/"
}

# A fresh archive folder, so an old build's files never ship with this one.
if (Test-Path $Out) { Remove-Item -Recurse -Force $Out }
New-Item -ItemType Directory -Force -Path $Out | Out-Null
[Environment]::SetEnvironmentVariable('UE-LocalDataCachePath', (Join-Path $Work 'ddc'), 'Process')
Invoke-Checked 'BuildCookRun Win64' {
	# WinPlatform.Automation.cs adds -patchpaddingalign=2048, which clamps -blocksize= down in
	# IoStoreUtilities.cpp; -iostorepatchpaddingalign= overrides CompressionBlockAlignment afterward.
	& "$Batch\RunUAT.bat" BuildCookRun "-project=$Proj\Veloverse.uproject" -platform=Win64 `
		-clientconfig=Development -build -cook -stage -pak -archive "-archivedirectory=$Out" `
		-nop4 -utf8output -unattended -ubtargs=-NoUBA `
		"-AdditionalIoStoreOptions=-iostorepatchpaddingalign=1048576"
}
if (-not (Test-Path "$Out\Windows\Veloverse.exe")) { throw "no Veloverse.exe in $Out\Windows" }
foreach ($Chart in $Charts) {
	$Staged = Join-Path "$Out\Windows\Veloverse\Content\Charts" $Chart.Name
	if (!(Test-Path -LiteralPath $Staged -PathType Leaf) -or
	    (Get-FileHash -LiteralPath $Staged).Hash -ne (Get-FileHash -LiteralPath $Chart.FullName).Hash) {
		throw "chart $($Chart.Name) missing or different in the Windows archive"
	}
}
Copy-Item -Force "$Repo\.ai\release-notes.md" "$Out\Windows\README.md"
$NoticesFile = "$Out\Windows\NOTICES.txt"
$NoticeSrc = "$Repo\scripts\unreal_notice.txt"
$Notice = [System.IO.File]::ReadAllText($NoticeSrc, [System.Text.Encoding]::UTF8).TrimEnd()
$Marker = ($Notice -split "`r?`n")[-1]
$Existing = if (Test-Path $NoticesFile) { [System.IO.File]::ReadAllText($NoticesFile, [System.Text.Encoding]::UTF8).TrimEnd() } else { '' }
if (-not $Existing.Contains($Marker)) {
	$Combined = if ($Existing) { "$Existing`n`n$Notice`n" } else { "$Notice`n" }
	# Write a new file rather than appending so any hard link to the engine's NOTICES.txt is broken.
	$TmpNotices = "$NoticesFile.tmp"
	[System.IO.File]::WriteAllText($TmpNotices, $Combined, (New-Object System.Text.UTF8Encoding $false))
	Move-Item -Force $TmpNotices $NoticesFile
}
# Players get no debug symbols (Veloverse.pdb alone is ~400 MB). They stay beside the game, in
# symbols\, to read a crash report against.
New-Item -ItemType Directory -Force -Path "$Out\symbols" | Out-Null
Get-ChildItem -Recurse -File -Filter *.pdb "$Out\Windows" | Move-Item -Destination "$Out\symbols" -Force

$size = '{0:N1} GB' -f ((Get-ChildItem -Recurse -File "$Out\Windows" | Measure-Object Length -Sum).Sum / 1GB)
Write-Host "built $Out\Windows ($size)"
