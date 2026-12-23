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
and audio over it the way package_snapshot.sh does, then BuildCookRun -platform=Win64 archives
the game to $env:VELOVERSE_WORK\out\<version>\Windows and makensis wraps it in
Veloverse-Setup-<version>.exe beside it.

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
# A tag arrives as v0.9.0 (veloverse/v0.9.0 in the monorepo); the installer and folders want 0.9.0.
$Version = $Version -replace '^(.*/)?v(?=\d)', '' -replace '[^0-9A-Za-z._-]', '-'

function Invoke-Checked([string] $What, [scriptblock] $Block) {
	Write-Host "== $What"
	# Native tools report progress on stderr (go's "downloading ..."), which Windows PowerShell 5.1
	# can raise as a terminating error under Stop. Judge them by their exit code alone.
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
New-Item -ItemType Directory -Force -Path "$Proj\Config", "$Proj\Content\Menu\Cursors", "$Proj\Content\Audio", "$Proj\Build\Windows" | Out-Null
# The game exe's icon, which Unreal reads from Build\Windows (scripts/make_icons.sh).
Copy-Item -Force "$Repo\Veloverse\Build\Windows\Application.ico" "$Proj\Build\Windows\"
Copy-Item -Force "$Repo\Veloverse\Config\*.ini" "$Proj\Config\"
Copy-Item -Force "$Repo\Veloverse\Veloverse.uproject" "$Proj\"
Copy-Item -Force "$Repo\Veloverse\Cursors\*.png" "$Proj\Content\Menu\Cursors\"
Copy-Item -Force "$Repo\Veloverse\Fonts\Lucide.ttf", "$Repo\Veloverse\Fonts\Lucide-LICENSE.txt" "$Proj\Content\Menu\"
Copy-Item -Force "$Repo\Veloverse\Content\Audio\*" "$Proj\Content\Audio\"
# The last start-screen song stays in the host Content for older checkouts; nothing here loads it.
Remove-Item -Force -ErrorAction SilentlyContinue "$Proj\Content\Audio\menu_main.wav"
$global:LASTEXITCODE = 0

# A fresh archive folder, so an old build's files never ship with this one.
if (Test-Path $Out) { Remove-Item -Recurse -Force $Out }
New-Item -ItemType Directory -Force -Path $Out | Out-Null
[Environment]::SetEnvironmentVariable('UE-LocalDataCachePath', (Join-Path $Work 'ddc'), 'Process')
# -prereqs stages Epic's prerequisites installer (the VC++ runtime), which the NSIS installer runs.
Invoke-Checked 'BuildCookRun Win64' {
	& "$Batch\RunUAT.bat" BuildCookRun "-project=$Proj\Veloverse.uproject" -platform=Win64 `
		-clientconfig=Development -build -cook -stage -pak -prereqs -archive "-archivedirectory=$Out" `
		-nop4 -utf8output -unattended -ubtargs=-NoUBA
}
if (-not (Test-Path "$Out\Windows\Veloverse.exe")) { throw "no Veloverse.exe in $Out\Windows" }
Copy-Item -Force "$Repo\.ai\release-notes.md" "$Out\Windows\README.md"
# Players get no debug symbols (Veloverse.pdb alone is ~400 MB), as release.sh does on Linux.
# They stay beside the parts, in symbols\, to read a crash report against.
New-Item -ItemType Directory -Force -Path "$Out\symbols" | Out-Null
Get-ChildItem -Recurse -File -Filter *.pdb "$Out\Windows" | Move-Item -Destination "$Out\symbols" -Force

# Pack Windows\ into a zip and split into < 1.8 GiB parts so every asset stays under GitHub
# Releases' 2 GiB single-file limit (consumed by veloverse-windows-x86_64.exe).
$zipName = "Veloverse-$Version-windows-x86_64.zip"
$zipPath = Join-Path $Out $zipName
$partsDir = Join-Path $Out 'parts'
New-Item -ItemType Directory -Force -Path $partsDir | Out-Null
Write-Host "== packing $zipName"
Add-Type -AssemblyName System.IO.Compression.FileSystem
[System.IO.Compression.ZipFile]::CreateFromDirectory("$Out\Windows", $zipPath, [System.IO.Compression.CompressionLevel]::Optimal, $false)
$archiveSha = (Get-FileHash -Algorithm SHA256 $zipPath).Hash.ToLower()
$totalBytes = (Get-Item $zipPath).Length
$unpackedBytes = (Get-ChildItem -Recurse -File "$Out\Windows" | Measure-Object Length -Sum).Sum

$chunkSize = 1800MB
$inStream = [System.IO.File]::OpenRead($zipPath)
$partList = @()
$buf = New-Object byte[] (4MB)
$idx = 0
try {
	while ($inStream.Position -lt $inStream.Length) {
		$suffix = "{0}{1}" -f [char](97 + [int][math]::Floor($idx / 26)), [char](97 + ($idx % 26))
		$pName = "$zipName.part-$suffix"
		$pPath = Join-Path $partsDir $pName
		$outStream = [System.IO.File]::Create($pPath)
		$written = 0L
		try {
			while ($written -lt $chunkSize -and $inStream.Position -lt $inStream.Length) {
				$want = [int][math]::Min($buf.Length, $chunkSize - $written)
				$n = $inStream.Read($buf, 0, $want)
				if ($n -le 0) { break }
				$outStream.Write($buf, 0, $n)
				$written += $n
			}
		} finally {
			$outStream.Close()
		}
		$pSha = (Get-FileHash -Algorithm SHA256 $pPath).Hash.ToLower()
		# No url: $Version has lost the tag's v, so release.yml's publish job adds them from the tag.
		$partList += [ordered]@{ name = $pName; sha256 = $pSha; bytes = $written }
		$idx++
	}
} finally {
	$inStream.Close()
}
Remove-Item -Force $zipPath

$utf8NoBom = [Text.UTF8Encoding]::new($false)
$shaLines = $partList | ForEach-Object { "$($_.sha256)  $($_.name)" }
[IO.File]::WriteAllLines((Join-Path $partsDir 'SHA256SUMS-windows.txt'), $shaLines, $utf8NoBom)
$meta = [ordered]@{
	archive = $zipName
	archive_sha256 = $archiveSha
	total_bytes = $totalBytes
	unpacked_bytes = $unpackedBytes
	parts = $partList
}
[IO.File]::WriteAllText((Join-Path $partsDir 'windows-platform.json'), ($meta | ConvertTo-Json -Depth 4), $utf8NoBom)

# Build the tiny (~4 MB) NSIS setup wizard wrapping the static Go launcher (which downloads
# and verifies the split parts above).
$go = (Get-Command go -ErrorAction SilentlyContinue).Source
$makensis = (Get-Command makensis -ErrorAction SilentlyContinue).Source
if (-not $makensis) { $makensis = "${env:ProgramFiles(x86)}\NSIS\makensis.exe" }
if ($go -and (Test-Path $makensis)) {
	$launcherExe = Join-Path $Out 'veloverse-windows-x86_64.exe'
	Invoke-Checked 'build Go launcher' {
		$env:GOWORK = 'off'
		$env:CGO_ENABLED = '0'
		$env:GOOS = 'windows'
		$env:GOARCH = 'amd64'
		Push-Location $Repo
		try {
			& $go build -trimpath -ldflags='-s -w -H=windowsgui' -o $launcherExe ./cmd/veloverse
		} finally {
			Pop-Location
		}
	}
	$verClean = $Version.TrimStart('v')
	$setupOut = Join-Path $partsDir "Veloverse-Setup-$Version.exe"
	Invoke-Checked 'makensis' {
		& $makensis "-DLAUNCHER_EXE=$launcherExe" "-DVERSION=$verClean" "-DOUT_FILE=$setupOut" "$Repo\scripts\veloverse.nsi"
	}
	# Also emit a versionless copy so /releases/latest/download/Veloverse-Setup.exe is a stable direct link.
	Copy-Item -Force $setupOut (Join-Path $partsDir 'Veloverse-Setup.exe')
} elseif ($env:VELOVERSE_RELEASE -eq '1') {
	throw "release v$Version requires both go ('$go') and makensis ('$makensis') to build Setup.exe"
} else {
	Write-Host "== skipping NSIS setup (go='$go', makensis='$makensis')"
}

$size = '{0:N1} GB' -f ($totalBytes / 1GB)
Write-Host "built $Out ($size in $($partList.Count) parts): $partsDir"
if ($env:GITHUB_OUTPUT) {
	Add-Content $env:GITHUB_OUTPUT "version=$Version"
	Add-Content $env:GITHUB_OUTPUT "parts_dir=$partsDir"
}
