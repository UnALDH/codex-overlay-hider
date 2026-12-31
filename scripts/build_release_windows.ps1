<#
.SYNOPSIS
    构建 codex-overlay-hider 的 Windows 原生 + 旧版 Python 双轨 Release ZIP 包并生成 SHA256SUMS.txt。
.PARAMETER Version
    版本号标签，例如 0.4.0 或 v0.4.0。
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

function Resolve-GoExecutable {
    $cmd = Get-Command go -ErrorAction SilentlyContinue
    if ($null -ne $cmd -and -not [string]::IsNullOrWhiteSpace($cmd.Source)) {
        return $cmd.Source
    }
    $fallbackCandidates = @(
        "D:\Go\bin\go.exe",
        "C:\Go\bin\go.exe",
        "C:\Program Files\Go\bin\go.exe"
    )
    foreach ($candidate in $fallbackCandidates) {
        if (Test-Path $candidate) {
            return $candidate
        }
    }
    throw "未找到 Go 编译器（已检查 PATH 与常见安装目录如 D:\Go\bin\go.exe）。"
}

function Copy-FilteredDirectory {
    param(
        [Parameter(Mandatory = $true)]
        [string]$SourceDir,

        [Parameter(Mandatory = $true)]
        [string]$DestDir
    )
    if (-not (Test-Path $SourceDir)) {
        return
    }
    Get-ChildItem -Path $SourceDir -Recurse -File | ForEach-Object {
        $relative = $_.FullName.Substring($SourceDir.Length).TrimStart('\', '/')
        if ($relative -match '(^|[\\/])(__pycache__|\.git|tests)([\\/]|$)' -or $_.Extension -eq '.pyc') {
            return
        }
        $targetFile = Join-Path $DestDir $relative
        $targetParent = Split-Path -Parent $targetFile
        if (-not (Test-Path $targetParent)) {
            New-Item -ItemType Directory -Path $targetParent -Force | Out-Null
        }
        Copy-Item -Path $_.FullName -Destination $targetFile -Force
    }
}

$RepoRoot = Split-Path -Parent $PSScriptRoot
$WindowsDir = Join-Path $RepoRoot "windows"
$WindowsBinDir = Join-Path $WindowsDir "bin"
$GoExe = Resolve-GoExecutable

$ResolvedOut = if ([System.IO.Path]::IsPathRooted($OutputDir)) {
    $OutputDir
} else {
    Join-Path $RepoRoot $OutputDir
}

$SafeVersion = ($Version.Trim() -replace '[^a-zA-Z0-9._-]', '-')
if ([string]::IsNullOrWhiteSpace($SafeVersion)) {
    $SafeVersion = "v0.0.0-local"
}

if (-not (Test-Path (Join-Path $WindowsDir "go.mod"))) {
    throw "缺少 windows/go.mod，无法构建 Go 原生双二进制。"
}

if (-not (Test-Path $WindowsBinDir)) {
    New-Item -ItemType Directory -Path $WindowsBinDir -Force | Out-Null
}

$GuiOut = Join-Path $WindowsBinDir "codex-overlay-hider.exe"
$CliOut = Join-Path $WindowsBinDir "codex-overlay-hider-cli.exe"

Write-Host "使用 Go 编译器: $GoExe"
Push-Location $WindowsDir
try {
    $guiArgs = @("build", "-trimpath", "-ldflags=-s -w -H=windowsgui", "-o", $GuiOut, "./cmd/codex-overlay-hider")
    & $GoExe @guiArgs
    if ($LASTEXITCODE -ne 0) {
        throw "编译 codex-overlay-hider.exe 失败 (exit=$LASTEXITCODE)"
    }

    $cliArgs = @("build", "-trimpath", "-ldflags=-s -w", "-o", $CliOut, "./cmd/codex-overlay-hider-cli")
    & $GoExe @cliArgs
    if ($LASTEXITCODE -ne 0) {
        throw "编译 codex-overlay-hider-cli.exe 失败 (exit=$LASTEXITCODE)"
    }
} finally {
    Pop-Location
}

if (-not (Test-Path $GuiOut) -or -not (Test-Path $CliOut)) {
    throw "构建产物缺失，预期存在 $GuiOut 与 $CliOut"
}

$PackageName = "codex-overlay-hider-windows-$SafeVersion"
$StageDir = Join-Path $ResolvedOut $PackageName
$ZipName = "$PackageName.zip"
$ZipPath = Join-Path $ResolvedOut $ZipName
$ChecksumPath = Join-Path $ResolvedOut "SHA256SUMS.txt"

if (-not (Test-Path $ResolvedOut)) {
    New-Item -ItemType Directory -Path $ResolvedOut -Force | Out-Null
}
if (Test-Path $StageDir) {
    Remove-Item -Path $StageDir -Recurse -Force
}
if (Test-Path $ZipPath) {
    Remove-Item -Path $ZipPath -Force
}

New-Item -ItemType Directory -Path $StageDir -Force | Out-Null

# 1. 原生双 exe 放置于包根目录（与 overlay_mcp_server.py 的 repo_root 探测逻辑开箱对齐）
Copy-Item -Path $GuiOut -Destination (Join-Path $StageDir "codex-overlay-hider.exe") -Force
Copy-Item -Path $CliOut -Destination (Join-Path $StageDir "codex-overlay-hider-cli.exe") -Force

# 2. 旧版 Python 双轨兜底文件原位保留在根目录（同时让 overlay_mcp_server.py 自动识别包根目录并支持回退）
$RequiredRootFiles = @(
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
    "ROADMAP.md",
    "LICENSE"
)

foreach ($rel in $RequiredRootFiles) {
    $src = Join-Path $RepoRoot $rel
    if (-not (Test-Path $src)) {
        throw "缺少必需文件: $rel"
    }
    Copy-Item -Path $src -Destination (Join-Path $StageDir $rel) -Force
}

# 3. 插件安装辅助脚本
$InstallScriptSrc = Join-Path $RepoRoot "scripts\install_codex_plugin.ps1"
if (-not (Test-Path $InstallScriptSrc)) {
    throw "缺少必需脚本: scripts\install_codex_plugin.ps1"
}
$StageScriptsDir = Join-Path $StageDir "scripts"
New-Item -ItemType Directory -Path $StageScriptsDir -Force | Out-Null
Copy-Item -Path $InstallScriptSrc -Destination (Join-Path $StageScriptsDir "install_codex_plugin.ps1") -Force

# 4. Codex 本地 Marketplace 与插件目录
$OptionalDirs = @(".agents", "plugins")
foreach ($dirName in $OptionalDirs) {
    $srcDir = Join-Path $RepoRoot $dirName
    $dstDir = Join-Path $StageDir $dirName
    Copy-FilteredDirectory -SourceDir $srcDir -DestDir $dstDir
}

# 与 macOS Release 对称：同时将双原生 exe 放入 plugins/codex-overlay-hider/bin/，避免宿主仅缓存插件子目录时失联
$StagePluginDir = Join-Path $StageDir "plugins\codex-overlay-hider"
if (Test-Path $StagePluginDir) {
    $StagePluginBinDir = Join-Path $StagePluginDir "bin"
    if (-not (Test-Path $StagePluginBinDir)) {
        New-Item -ItemType Directory -Path $StagePluginBinDir -Force | Out-Null
    }
    Copy-Item -Path $GuiOut -Destination (Join-Path $StagePluginBinDir "codex-overlay-hider.exe") -Force
    Copy-Item -Path $CliOut -Destination (Join-Path $StagePluginBinDir "codex-overlay-hider-cli.exe") -Force
}

# 5. 使用 ZipArchive 构建规范正斜杠 '/' 条目的 ZIP，并输出 GNU sha256sum 兼容格式的 SHA256SUMS.txt（UTF-8 无 BOM）
Add-Type -AssemblyName System.IO.Compression
Add-Type -AssemblyName System.IO.Compression.FileSystem

$zipStream = $null
$zipArchive = $null
try {
    $zipStream = [System.IO.File]::Open($ZipPath, [System.IO.FileMode]::Create)
    $zipArchive = New-Object System.IO.Compression.ZipArchive($zipStream, [System.IO.Compression.ZipArchiveMode]::Create, $false)
    $stageFiles = Get-ChildItem -Path $StageDir -Recurse -File | Sort-Object FullName
    foreach ($file in $stageFiles) {
        $relative = $file.FullName.Substring($StageDir.Length).TrimStart('\', '/') -replace '\\', '/'
        $entryName = "$PackageName/$relative"
        [void][System.IO.Compression.ZipFileExtensions]::CreateEntryFromFile(
            $zipArchive,
            $file.FullName,
            $entryName,
            [System.IO.Compression.CompressionLevel]::Optimal
        )
    }
} finally {
    if ($null -ne $zipArchive) {
        $zipArchive.Dispose()
    }
    if ($null -ne $zipStream) {
        $zipStream.Dispose()
    }
}
Remove-Item -Path $StageDir -Recurse -Force

$Hash = (Get-FileHash -Path $ZipPath -Algorithm SHA256).Hash.ToLowerInvariant()
$ChecksumLine = "$Hash  $ZipName`n"
$Utf8NoBom = New-Object System.Text.UTF8Encoding($false)
[System.IO.File]::WriteAllText($ChecksumPath, $ChecksumLine, $Utf8NoBom)

$GuiSize = (Get-Item $GuiOut).Length
$CliSize = (Get-Item $CliOut).Length
$ZipSize = (Get-Item $ZipPath).Length

Write-Host "已编译 codex-overlay-hider.exe: $GuiSize bytes"
Write-Host "已编译 codex-overlay-hider-cli.exe: $CliSize bytes"
Write-Host "已生成 Windows 双轨发布包: $ZipPath ($ZipSize bytes)"
Write-Host "已生成 SHA256SUMS.txt: $ChecksumPath"
Write-Host "SHA256: $Hash  $ZipName"
