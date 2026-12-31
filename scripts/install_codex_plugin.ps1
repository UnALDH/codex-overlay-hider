<#
.SYNOPSIS
    幂等安装、卸载或检查 Codex 客户端本地 Marketplace 插件 codex-overlay-hider 的 config.toml 注册状态。
.PARAMETER Action
    操作类型：install（默认）、uninstall 或 status。
.PARAMETER ConfigPath
    Codex config.toml 路径，默认 %USERPROFILE%\.codex\config.toml。
.PARAMETER SourcePath
    仓库或解压包根目录路径，默认本脚本上级目录。
.PARAMETER BackupDir
    可选备份目录；为空时备份到配置文件同级目录。
#>
param(
    [Parameter(Mandatory = $false)]
    [ValidateSet("install", "uninstall", "status")]
    [string]$Action = "install",

    [Parameter(Mandatory = $false)]
    [string]$ConfigPath = "",

    [Parameter(Mandatory = $false)]
    [string]$SourcePath = "",

    [Parameter(Mandatory = $false)]
    [string]$BackupDir = ""
)

$ErrorActionPreference = "Stop"

$TargetMarketplaceHeader = "marketplaces.codex-overlay-hider"
$TargetPluginHeader = 'plugins."codex-overlay-hider@codex-overlay-hider"'

function Resolve-NormalizedFullPath {
    param([string]$InputPath)
    if ([System.IO.Path]::IsPathRooted($InputPath)) {
        return [System.IO.Path]::GetFullPath($InputPath)
    }
    return [System.IO.Path]::GetFullPath((Join-Path (Get-Location).ProviderPath $InputPath))
}

if ([string]::IsNullOrWhiteSpace($ConfigPath)) {
    $ConfigPath = Join-Path $env:USERPROFILE ".codex\config.toml"
}
$ConfigPath = Resolve-NormalizedFullPath -InputPath $ConfigPath

if ([string]::IsNullOrWhiteSpace($SourcePath)) {
    $SourcePath = Split-Path -Parent $PSScriptRoot
}
$SourcePath = Resolve-NormalizedFullPath -InputPath $SourcePath

if (-not [string]::IsNullOrWhiteSpace($BackupDir)) {
    $BackupDir = Resolve-NormalizedFullPath -InputPath $BackupDir
}

function Strip-TomlInlineComment {
    param([string]$Line)
    $inDouble = $false
    $inSingle = $false
    $escaped = $false
    for ($i = 0; $i -lt $Line.Length; $i++) {
        $ch = $Line[$i]
        if ($inDouble) {
            if ($escaped) {
                $escaped = $false
                continue
            }
            if ($ch -eq '\') {
                $escaped = $true
                continue
            }
            if ($ch -eq '"') {
                $inDouble = $false
            }
            continue
        }
        if ($inSingle) {
            if ($ch -eq "'") {
                $inSingle = $false
            }
            continue
        }
        if ($ch -eq '"') {
            $inDouble = $true
            continue
        }
        if ($ch -eq "'") {
            $inSingle = $true
            continue
        }
        if ($ch -eq '#') {
            return $Line.Substring(0, $i)
        }
    }
    return $Line
}

function Get-NormalizedTomlTableKey {
    param([string]$Line)
    $clean = (Strip-TomlInlineComment -Line $Line).Trim()
    # 排除数组表 [[...]]，仅识别标准单层表 [...]
    if ($clean.Length -lt 3 -or $clean.StartsWith("[[") -or -not $clean.StartsWith("[") -or -not $clean.EndsWith("]")) {
        return $null
    }
    $inner = $clean.Substring(1, $clean.Length - 2).Trim()
    # 按引号外点号切分各段，规范化引号与空白
    $parts = New-Object System.Collections.Generic.List[string]
    $buf = New-Object System.Text.StringBuilder
    $inDouble = $false
    $inSingle = $false
    $escaped = $false
    for ($i = 0; $i -lt $inner.Length; $i++) {
        $ch = $inner[$i]
        if ($inDouble) {
            if ($escaped) {
                [void]$buf.Append($ch)
                $escaped = $false
                continue
            }
            if ($ch -eq '\') {
                $escaped = $true
                continue
            }
            if ($ch -eq '"') {
                $inDouble = $false
                continue
            }
            [void]$buf.Append($ch)
            continue
        }
        if ($inSingle) {
            if ($ch -eq "'") {
                $inSingle = $false
                continue
            }
            [void]$buf.Append($ch)
            continue
        }
        if ($ch -eq '"') {
            $inDouble = $true
            continue
        }
        if ($ch -eq "'") {
            $inSingle = $true
            continue
        }
        if ($ch -eq '.') {
            $parts.Add($buf.ToString().Trim())
            [void]$buf.Clear()
            continue
        }
        [void]$buf.Append($ch)
    }
    if ($inDouble -or $inSingle) {
        return $null
    }
    $parts.Add($buf.ToString().Trim())
    return ($parts -join ".")
}

function Parse-TomlSections {
    param([string]$Text)
    $newline = "`n"
    if ($Text.Contains("`r`n")) {
        $newline = "`r`n"
    }
    $rawLines = if ($Text.Length -eq 0) {
        @()
    } else {
        $Text -split "\r?\n", -1
    }

    $sections = New-Object System.Collections.Generic.List[object]
    $preamble = New-Object System.Collections.Generic.List[string]
    $currentKey = $null
    $currentLines = $null
    $inMultiline = ""

    foreach ($line in $rawLines) {
        $wasInMultiline = ($inMultiline.Length -gt 0)
        $tableKey = if ($wasInMultiline) { $null } else { Get-NormalizedTomlTableKey -Line $line }

        # 跟踪 TOML 多行字符串（""" 或 '''），避免其内部出现的 [xxx] 被误判为新段落
        $i = 0
        $inSingleLineDouble = $false
        $inSingleLineSingle = $false
        $escaped = $false
        while ($i -lt $line.Length) {
            if ($inMultiline -eq '"""') {
                if ($escaped) {
                    $escaped = $false
                    $i++
                    continue
                }
                if ($line[$i] -eq '\') {
                    $escaped = $true
                    $i++
                    continue
                }
                if (($i + 2 -lt $line.Length) -and ($line.Substring($i, 3) -eq '"""')) {
                    $inMultiline = ""
                    $i += 3
                    continue
                }
                $i++
                continue
            }
            if ($inMultiline -eq "'''") {
                if (($i + 2 -lt $line.Length) -and ($line.Substring($i, 3) -eq "'''")) {
                    $inMultiline = ""
                    $i += 3
                    continue
                }
                $i++
                continue
            }
            if ($inSingleLineDouble) {
                if ($escaped) {
                    $escaped = $false
                    $i++
                    continue
                }
                if ($line[$i] -eq '\') {
                    $escaped = $true
                    $i++
                    continue
                }
                if ($line[$i] -eq '"') {
                    $inSingleLineDouble = $false
                }
                $i++
                continue
            }
            if ($inSingleLineSingle) {
                if ($line[$i] -eq "'") {
                    $inSingleLineSingle = $false
                }
                $i++
                continue
            }
            $ch = $line[$i]
            if ($ch -eq '#') {
                break
            }
            if (($i + 2 -lt $line.Length) -and ($line.Substring($i, 3) -eq '"""')) {
                $inMultiline = '"""'
                $i += 3
                continue
            }
            if (($i + 2 -lt $line.Length) -and ($line.Substring($i, 3) -eq "'''")) {
                $inMultiline = "'''"
                $i += 3
                continue
            }
            if ($ch -eq '"') {
                $inSingleLineDouble = $true
                $i++
                continue
            }
            if ($ch -eq "'") {
                $inSingleLineSingle = $true
                $i++
                continue
            }
            $i++
        }

        if ($null -ne $tableKey) {
            if ($null -ne $currentKey) {
                $sections.Add([PSCustomObject]@{
                    Key = $currentKey
                    Lines = $currentLines
                })
            }
            $currentKey = $tableKey
            $currentLines = New-Object System.Collections.Generic.List[string]
            $currentLines.Add($line)
        } else {
            if ($null -eq $currentKey) {
                $preamble.Add($line)
            } else {
                $currentLines.Add($line)
            }
        }
    }
    if ($null -ne $currentKey) {
        $sections.Add([PSCustomObject]@{
            Key = $currentKey
            Lines = $currentLines
        })
    }

    return [PSCustomObject]@{
        Newline = $newline
        Preamble = $preamble
        Sections = $sections
    }
}

function Is-TargetSection {
    param([string]$Key)
    return ($Key -eq "marketplaces.codex-overlay-hider") -or ($Key -eq "plugins.codex-overlay-hider@codex-overlay-hider")
}

function Get-SectionFieldValue {
    param(
        [object]$Section,
        [string]$FieldName
    )
    if ($null -eq $Section) {
        return $null
    }
    for ($i = 1; $i -lt $Section.Lines.Count; $i++) {
        $clean = (Strip-TomlInlineComment -Line $Section.Lines[$i]).Trim()
        if ($clean -match ("^" + [regex]::Escape($FieldName) + "\s*=\s*(.+)$")) {
            $val = $Matches[1].Trim()
            if (($val.StartsWith('"') -and $val.EndsWith('"')) -or ($val.StartsWith("'") -and $val.EndsWith("'"))) {
                $inner = $val.Substring(1, $val.Length - 2)
                if ($val.StartsWith('"')) {
                    $inner = $inner.Replace('\\', '\').Replace('\"', '"')
                }
                return $inner
            }
            return $val
        }
    }
    return $null
}

function Escape-TomlBasicString {
    param([string]$Value)
    return $Value.Replace('\', '\\').Replace('"', '\"')
}

function Write-Utf8NoBomAtomic {
    param(
        [string]$Path,
        [string]$Content
    )
    $parent = Split-Path -Parent $Path
    if (-not [string]::IsNullOrWhiteSpace($parent) -and -not (Test-Path $parent)) {
        New-Item -ItemType Directory -Path $parent -Force | Out-Null
    }
    $tmpPath = Join-Path $parent (".codex-config-" + [Guid]::NewGuid().ToString("N") + ".tmp")
    $utf8NoBom = New-Object System.Text.UTF8Encoding($false)
    try {
        [System.IO.File]::WriteAllText($tmpPath, $Content, $utf8NoBom)
        if (Test-Path $Path) {
            Move-Item -Path $tmpPath -Destination $Path -Force
        } else {
            Move-Item -Path $tmpPath -Destination $Path
        }
    } catch {
        if (Test-Path $tmpPath) {
            Remove-Item -Path $tmpPath -Force -ErrorAction SilentlyContinue
        }
        throw
    }
}

function Backup-ConfigFile {
    param(
        [string]$Path,
        [string]$CustomBackupDir
    )
    if (-not (Test-Path $Path)) {
        return $null
    }
    $targetDir = if ([string]::IsNullOrWhiteSpace($CustomBackupDir)) {
        Split-Path -Parent $Path
    } else {
        $CustomBackupDir
    }
    if (-not (Test-Path $targetDir)) {
        New-Item -ItemType Directory -Path $targetDir -Force | Out-Null
    }
    $fileName = Split-Path -Leaf $Path
    $stamp = (Get-Date).ToString("yyyyMMdd-HHmmss-fff")
    $backupPath = Join-Path $targetDir "$fileName.bak.$stamp"
    $idx = 1
    while (Test-Path $backupPath) {
        $backupPath = Join-Path $targetDir "$fileName.bak.$stamp-$idx"
        $idx++
    }
    Copy-Item -Path $Path -Destination $backupPath -Force
    return $backupPath
}

function Build-ConfigText {
    param(
        [object]$Parsed,
        [array]$KeptSections,
        [array]$AppendBlocks
    )
    $nl = $Parsed.Newline
    $blocks = New-Object System.Collections.Generic.List[string]

    $preambleText = ($Parsed.Preamble -join $nl).TrimEnd("`r", "`n")
    if (-not [string]::IsNullOrWhiteSpace($preambleText)) {
        $blocks.Add($preambleText)
    }

    foreach ($sec in $KeptSections) {
        $secText = ($sec.Lines -join $nl).TrimEnd("`r", "`n")
        if (-not [string]::IsNullOrWhiteSpace($secText)) {
            $blocks.Add($secText)
        }
    }

    foreach ($block in $AppendBlocks) {
        if (-not [string]::IsNullOrWhiteSpace($block)) {
            $blocks.Add($block.TrimEnd("`r", "`n"))
        }
    }

    if ($blocks.Count -eq 0) {
        return ""
    }
    return (($blocks -join ($nl + $nl)) + $nl)
}

function Read-ConfigRaw {
    param([string]$Path)
    if (-not (Test-Path $Path)) {
        return ""
    }
    return [System.IO.File]::ReadAllText($Path, [System.Text.Encoding]::UTF8)
}

function Get-BackendHint {
    param([string]$RootPath)
    if ([string]::IsNullOrWhiteSpace($RootPath) -or -not (Test-Path $RootPath)) {
        return "missing_source"
    }
    $cliCandidates = @(
        (Join-Path $RootPath "windows\bin\codex-overlay-hider-cli.exe"),
        (Join-Path $RootPath "codex-overlay-hider-cli.exe")
    )
    foreach ($c in $cliCandidates) {
        if (Test-Path $c) {
            return "native_cli ($c)"
        }
    }
    $guiCandidates = @(
        (Join-Path $RootPath "windows\bin\codex-overlay-hider.exe"),
        (Join-Path $RootPath "codex-overlay-hider.exe")
    )
    foreach ($c in $guiCandidates) {
        if (Test-Path $c) {
            return "native_gui ($c)"
        }
    }
    $legacy = Join-Path $RootPath "hider.py"
    if (Test-Path $legacy) {
        return "legacy_python ($legacy)"
    }
    return "unknown"
}

switch ($Action) {
    "status" {
        if (-not (Test-Path $ConfigPath)) {
            Write-Host "状态: 未安装（配置文件不存在: $ConfigPath）"
            exit 0
        }
        $raw = Read-ConfigRaw -Path $ConfigPath
        $parsed = Parse-TomlSections -Text $raw
        $mpSec = $parsed.Sections | Where-Object { $_.Key -eq "marketplaces.codex-overlay-hider" } | Select-Object -First 1
        $plSec = $parsed.Sections | Where-Object { $_.Key -eq "plugins.codex-overlay-hider@codex-overlay-hider" } | Select-Object -First 1

        $mpPresent = $null -ne $mpSec
        $plPresent = $null -ne $plSec
        $srcVal = Get-SectionFieldValue -Section $mpSec -FieldName "source"
        $enabledVal = Get-SectionFieldValue -Section $plSec -FieldName "enabled"
        $srcExists = (-not [string]::IsNullOrWhiteSpace($srcVal)) -and (Test-Path $srcVal)

        if ($mpPresent -and $plPresent) {
            Write-Host "状态: 已注册"
        } elseif ($mpPresent -or $plPresent) {
            Write-Host "状态: 部分注册（建议执行 install 修复）"
        } else {
            Write-Host "状态: 未安装"
        }
        Write-Host "配置文件: $ConfigPath"
        Write-Host "marketplace 段落: $mpPresent"
        if ($mpPresent) {
            Write-Host "marketplace source: $srcVal (存在: $srcExists)"
            Write-Host "探测后端: $(Get-BackendHint -RootPath $srcVal)"
        }
        Write-Host "plugin 段落: $plPresent (enabled: $enabledVal)"
        exit 0
    }

    "install" {
        if (-not (Test-Path $SourcePath)) {
            throw "源目录不存在: $SourcePath"
        }
        $absSource = (Resolve-Path $SourcePath).Path
        $marketplaceJson = Join-Path $absSource ".agents\plugins\marketplace.json"
        $pluginJson = Join-Path $absSource "plugins\codex-overlay-hider\.codex-plugin\plugin.json"
        if (-not (Test-Path $marketplaceJson)) {
            throw "源目录缺少 .agents\plugins\marketplace.json: $absSource"
        }
        if (-not (Test-Path $pluginJson)) {
            throw "源目录缺少 plugins\codex-overlay-hider\.codex-plugin\plugin.json: $absSource"
        }

        $sourceForToml = Escape-TomlBasicString -Value ($absSource -replace '\\', '/')
        $raw = Read-ConfigRaw -Path $ConfigPath
        $parsed = Parse-TomlSections -Text $raw
        $nl = $parsed.Newline

        $kept = @($parsed.Sections | Where-Object { -not (Is-TargetSection -Key $_.Key) })
        $mpBlock = @(
            "[$TargetMarketplaceHeader]",
            'source_type = "local"',
            "source = `"$sourceForToml`""
        ) -join $nl
        $plBlock = @(
            "[$TargetPluginHeader]",
            "enabled = true"
        ) -join $nl

        $nextText = Build-ConfigText -Parsed $parsed -KeptSections $kept -AppendBlocks @($mpBlock, $plBlock)

        if ((Test-Path $ConfigPath) -and ($raw -eq $nextText)) {
            Write-Host "已安装且配置完全一致（幂等跳过写入，无新备份）。"
            Write-Host "配置文件: $ConfigPath"
            Write-Host "探测后端: $(Get-BackendHint -RootPath $absSource)"
            exit 0
        }

        $backupPath = Backup-ConfigFile -Path $ConfigPath -CustomBackupDir $BackupDir
        Write-Utf8NoBomAtomic -Path $ConfigPath -Content $nextText

        Write-Host "已成功安装 codex-overlay-hider 本地插件配置。"
        Write-Host "配置文件: $ConfigPath"
        if ($null -ne $backupPath) {
            Write-Host "原配置备份: $backupPath"
        }
        Write-Host "插件源路径: $absSource"
        Write-Host "探测后端: $(Get-BackendHint -RootPath $absSource)"
        Write-Host "提示: 请重启 Codex 客户端以加载插件。"
        exit 0
    }

    "uninstall" {
        if (-not (Test-Path $ConfigPath)) {
            Write-Host "配置文件不存在，无需卸载: $ConfigPath"
            exit 0
        }
        $raw = Read-ConfigRaw -Path $ConfigPath
        $parsed = Parse-TomlSections -Text $raw
        $removedCount = @($parsed.Sections | Where-Object { Is-TargetSection -Key $_.Key }).Count
        if ($removedCount -eq 0) {
            Write-Host "未发现 codex-overlay-hider 注册段落，无需修改。"
            exit 0
        }

        $kept = @($parsed.Sections | Where-Object { -not (Is-TargetSection -Key $_.Key) })
        $nextText = Build-ConfigText -Parsed $parsed -KeptSections $kept -AppendBlocks @()

        $backupPath = Backup-ConfigFile -Path $ConfigPath -CustomBackupDir $BackupDir
        Write-Utf8NoBomAtomic -Path $ConfigPath -Content $nextText

        Write-Host "已移除 codex-overlay-hider 插件注册段落（共 $removedCount 个段落）。"
        Write-Host "配置文件: $ConfigPath"
        if ($null -ne $backupPath) {
            Write-Host "原配置备份: $backupPath"
        }
        Write-Host "提示: 请重启 Codex 客户端使变更生效。"
        exit 0
    }
}
