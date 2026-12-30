<#
.SYNOPSIS
    构建 codex-overlay-hider 的 Windows 免编译便携版 Release ZIP 包。
.PARAMETER Version
    版本号标签，例如 v0.3.0。
.PARAMETER OutputDir
    输出目录，默认项目根目录下的 dist。
#>
param(
    [Parameter(Mandatory = $false)]
    [string]$Version = "v0.0.0-local",

    [Parameter(Mandatory = $false)]
    [string]$OutputDir = "dist"
)

$ErrorActionPreference = "Stop"

$RepoRoot = Split-Path -Parent $PSScriptRoot
$ResolvedOut = if ([System.IO.Path]::IsPathRooted($OutputDir)) {
    $OutputDir
} else {
    Join-Path $RepoRoot $OutputDir
}

$SafeVersion = ($Version.Trim() -replace '[^a-zA-Z0-9._-]', '-')
if ([string]::IsNullOrWhiteSpace($SafeVersion)) {
    $SafeVersion = "v0.0.0-local"
}

$PackageName = "codex-overlay-hider-windows-$SafeVersion"
$StageDir = Join-Path $ResolvedOut $PackageName
$ZipPath = Join-Path $ResolvedOut "$PackageName.zip"

if (Test-Path $StageDir) {
    Remove-Item -Path $StageDir -Recurse -Force
}
if (Test-Path $ZipPath) {
    Remove-Item -Path $ZipPath -Force
}

New-Item -ItemType Directory -Path $StageDir -Force | Out-Null

$RequiredFiles = @(
    "hider.py",
    "config.py",
    "core.py",
    "ipc.py",
    "matcher.py",
    "tray.py",
    "win32_api.py",
    "start_silent.bat",
    "start_debug.bat",
    "stop.bat",
    "README.md",
    "LICENSE"
)

foreach ($rel in $RequiredFiles) {
    $src = Join-Path $RepoRoot $rel
    if (-not (Test-Path $src)) {
        throw "缺少必需文件: $rel"
    }
    Copy-Item -Path $src -Destination (Join-Path $StageDir $rel) -Force
}

$OptionalDirs = @(".agents", "plugins")
foreach ($dirName in $OptionalDirs) {
    $srcDir = Join-Path $RepoRoot $dirName
    if (Test-Path $srcDir) {
        $dstDir = Join-Path $StageDir $dirName
        Get-ChildItem -Path $srcDir -Recurse -File | ForEach-Object {
            $relative = $_.FullName.Substring($srcDir.Length).TrimStart('\', '/')
            if ($relative -match '(^|[\\/])(__pycache__|\.git|tests)([\\/]|$)' -or $_.Extension -eq '.pyc') {
                return
            }
            $targetFile = Join-Path $dstDir $relative
            $targetParent = Split-Path -Parent $targetFile
            if (-not (Test-Path $targetParent)) {
                New-Item -ItemType Directory -Path $targetParent -Force | Out-Null
            }
            Copy-Item -Path $_.FullName -Destination $targetFile -Force
        }
    }
}

Compress-Archive -Path $StageDir -DestinationPath $ZipPath -CompressionLevel Optimal -Force
Remove-Item -Path $StageDir -Recurse -Force

Write-Host "已生成 Windows 便携包: $ZipPath"
