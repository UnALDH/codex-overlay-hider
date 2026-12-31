param(
    [string]$Version = "0.4.0",
    [string]$OutputDir = ""
)

$ErrorActionPreference = "Stop"

$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$WindowsDir = Join-Path $RepoRoot "windows"
$BinDir = Join-Path $WindowsDir "bin"
if ([string]::IsNullOrWhiteSpace($OutputDir)) {
    $OutputDir = Join-Path $RepoRoot "dist"
}

$GoCmd = Get-Command go -ErrorAction SilentlyContinue
if ($GoCmd) {
    $GoExe = $GoCmd.Source
} elseif (Test-Path "D:\Go\bin\go.exe") {
    $GoExe = "D:\Go\bin\go.exe"
} else {
    throw "Go compiler not found."
}

New-Item -ItemType Directory -Force -Path $BinDir | Out-Null
New-Item -ItemType Directory -Force -Path $OutputDir | Out-Null

$GuiExe = Join-Path $BinDir "codex-overlay-hider.exe"
$CliExe = Join-Path $BinDir "codex-overlay-hider-cli.exe"

Push-Location $WindowsDir
try {
    & $GoExe build -trimpath -ldflags="-s -w -H=windowsgui" -o $GuiExe .\cmd\codex-overlay-hider
    if ($LASTEXITCODE -ne 0) { throw "Failed to build codex-overlay-hider.exe" }
    & $GoExe build -trimpath -ldflags="-s -w" -o $CliExe .\cmd\codex-overlay-hider-cli
    if ($LASTEXITCODE -ne 0) { throw "Failed to build codex-overlay-hider-cli.exe" }
} finally {
    Pop-Location
}

$ZipName = "codex-overlay-hider-windows-$Version.zip"
$ZipPath = Join-Path $OutputDir $ZipName
if (Test-Path $ZipPath) { Remove-Item -Force $ZipPath }

Add-Type -AssemblyName System.IO.Compression
Add-Type -AssemblyName System.IO.Compression.FileSystem

$Archive = [System.IO.Compression.ZipFile]::Open($ZipPath, [System.IO.Compression.ZipArchiveMode]::Create)
try {
    $Entries = @(
        @{ Path = $GuiExe; Name = "codex-overlay-hider.exe" },
        @{ Path = $CliExe; Name = "codex-overlay-hider-cli.exe" },
        @{ Path = (Join-Path $RepoRoot "README.md"); Name = "README.md" },
        @{ Path = (Join-Path $RepoRoot "LICENSE"); Name = "LICENSE" }
    )
    foreach ($e in $Entries) {
        [System.IO.Compression.ZipFileExtensions]::CreateEntryFromFile(
            $Archive, $e.Path, $e.Name, [System.IO.Compression.CompressionLevel]::Optimal
        ) | Out-Null
    }
} finally {
    $Archive.Dispose()
}

$Hash = (Get-FileHash -Path $ZipPath -Algorithm SHA256).Hash.ToLowerInvariant()
$SumsPath = Join-Path $OutputDir "SHA256SUMS.txt"
$Utf8NoBom = New-Object System.Text.UTF8Encoding($false)
[System.IO.File]::WriteAllText($SumsPath, "$Hash  $ZipName`n", $Utf8NoBom)

Write-Host "Built: $ZipPath"
Write-Host "SHA256: $Hash"
