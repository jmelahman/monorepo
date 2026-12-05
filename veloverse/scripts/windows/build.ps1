<#
.SYNOPSIS
Builds Veloverse for Windows on the self-hosted runner (docs/windows-build.md).

.DESCRIPTION
-Mode compile builds the game module (Win64 Development) straight from the checkout; it needs
only the engine and Visual Studio, no Content.

-Mode package pulls Content from R2 into $env:VELOVERSE_WORK\Veloverse (default C:\veloverse;
later runs fetch changes only), lays this checkout's Source, Config, .uproject, cursors, icon font
and audio over it the way package_snapshot.sh does, then BuildCookRun -platform=Win64 archives
the game to $env:VELOVERSE_WORK\out\<version>\Windows and makensis wraps it in
Veloverse-Setup-<version>.exe beside it.

Runner environment (the runner's .env file or the machine's environment):
  UE_ROOT         the engine, holding Engine\Build\BatchFiles (default C:\Program Files\Epic Games\UE_5.8)
  VELOVERSE_WORK  the persistent workspace (default C:\veloverse)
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

# R2 -> the workspace. rclone reads the remote from the environment, so the key never reaches a
# config file or the log.
$envFile = if ($env:R2_ENV) { $env:R2_ENV } else { Join-Path $HOME '.config\opencycle\r2.env' }
if (-not (Test-Path $envFile)) { throw "no R2 credentials at $envFile; set R2_ENV" }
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
# Only the project: the generators' inputs (assets_gen, textures) stay on the Linux box. Source and
# Config come from this checkout below, so the code matches the commit; Content is whatever
# r2_sync.sh last pushed. copy, not sync: the bucket expires objects 30 days after upload, and a
# sync would delete whatever had expired there since the last push.
Invoke-Checked 'pull Content from R2' {
	rclone copy $remote $Proj --fast-list --transfers 32 --multi-thread-streams 8 `
		--filter '- /Intermediate/**' --filter '- /Saved/**' --filter '- /DerivedDataCache/**' `
		--filter '- /Source/**' --filter '- /Config/**' --filter '- *.log' `
		--stats 1m --stats-one-line -v
}
Remove-Item Env:RCLONE_CONFIG_R2_ACCESS_KEY_ID, Env:RCLONE_CONFIG_R2_SECRET_ACCESS_KEY

# The checkout over it. /MIR on Source so a file deleted in git leaves the build too.
Write-Host '== overlay the checkout'
robocopy "$Repo\Veloverse\Source" "$Proj\Source" /MIR /NJH /NJS /NFL /NDL /NP | Out-Null
if ($LASTEXITCODE -ge 8) { throw "robocopy Source failed with $LASTEXITCODE" }
New-Item -ItemType Directory -Force -Path "$Proj\Config", "$Proj\Content\Menu\Cursors", "$Proj\Content\Audio" | Out-Null
Copy-Item -Force "$Repo\Veloverse\Config\*.ini" "$Proj\Config\"
Copy-Item -Force "$Repo\Veloverse\Veloverse.uproject" "$Proj\"
Copy-Item -Force "$Repo\Veloverse\Cursors\*.png" "$Proj\Content\Menu\Cursors\"
Copy-Item -Force "$Repo\Veloverse\Fonts\Lucide.ttf", "$Repo\Veloverse\Fonts\Lucide-LICENSE.txt" "$Proj\Content\Menu\"
Copy-Item -Force "$Repo\Veloverse\Content\Audio\*" "$Proj\Content\Audio\"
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
Copy-Item -Force "$Repo\docs\release-notes.md" "$Out\Windows\README.md"

$makensis = (Get-Command makensis -ErrorAction SilentlyContinue).Source
if (-not $makensis) { $makensis = "${env:ProgramFiles(x86)}\NSIS\makensis.exe" }
if (-not (Test-Path $makensis)) { throw 'makensis not found; install NSIS' }
Invoke-Checked 'makensis' {
	& $makensis "-DSRC_DIR=$Out\Windows" "-DVERSION=$Version" "-DOUT_FILE=$Out\Veloverse-Setup-$Version.exe" "$Repo\scripts\veloverse.nsi"
}
$size = '{0:N1} GB' -f ((Get-ChildItem -Recurse -File $Out | Measure-Object Length -Sum).Sum / 1GB)
Write-Host "built $Out ($size): Windows\ and Veloverse-Setup-$Version.exe"
# The workflow uploads the installer as an artifact, and on a tag as a draft release.
if ($env:GITHUB_OUTPUT) {
	[IO.File]::AppendAllText($env:GITHUB_OUTPUT, "version=$Version`ninstaller=$Out\Veloverse-Setup-$Version.exe`n")
}
