# 一键构建（Windows 侧）：Python 组件（模板 B）→ Go/Wails -> dist -> 归档。
#
# 与 tools/build.sh 同责、同参数语义：
#   tools\build.ps1                 标准包
#   tools\build.ps1 -Full           整包（模板 B 带 tools\ 组件）
#   tools\build.ps1 -NoPython       复用 python\build\pyi\dist 里已有产物
#   tools\build.ps1 -PackageOnly    只组装与归档，不构建
#   tools\build.ps1 -Version 1.2.3  覆盖版本号
[CmdletBinding()]
param(
    [switch]$Full,
    [switch]$NoPython,
    [switch]$PackageOnly,
    [string]$Version = ''
)

$ErrorActionPreference = 'Stop'

$Root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$Config = @{}
Get-Content (Join-Path $PSScriptRoot 'config.env') | ForEach-Object {
    $line = $_.Trim()
    if ($line -eq '' -or $line.StartsWith('#')) { return }
    $i = $line.IndexOf('=')
    if ($i -lt 1) { return }
    $key = $line.Substring(0, $i).Trim()
    $value = $line.Substring($i + 1).Trim()
    # config.env 同时喂给 bash，多值只能写成 COMPONENTS="scraper dlre"（不写引号
    # 会被 source 拆成命令）。PowerShell 拿到的是带引号的字面量，不剥掉就会拼出
    # third_party\"scraper"\windows-amd64 这种路径。
    if ($value.Length -ge 2 -and
        (($value.StartsWith('"') -and $value.EndsWith('"')) -or
         ($value.StartsWith("'") -and $value.EndsWith("'")))) {
        $value = $value.Substring(1, $value.Length - 2)
    }
    $Config[$key] = $value
}
$Product = $Config['PRODUCT']
$Exe = $Config['EXE']
$GoModule = $Config['GO_MODULE']
$HasPython = $Config['HAS_PYTHON']
$PyPackage = $Config['PY_PACKAGE']
$PyBuildName = $Config['PY_BUILD_NAME']

function Die([string]$Text) { throw $Text }
function Step([string]$Text) { Write-Host ''; Write-Host "==> $Text" -ForegroundColor Cyan }
function Note([string]$Text) { Write-Host "    $Text" }

if (-not $Version) {
    if ($env:VERSION) {
        $Version = $env:VERSION -replace '^v', ''
    }
    else {
        $tag = (git -C $Root describe --tags --exact-match 2>$null)
        $Version = if ($tag) { $tag -replace '^v', '' } else { '0.0.0-dev' }
    }
}

$buildPython = ($HasPython -eq '1') -and (-not $NoPython) -and (-not $PackageOnly)
$buildApp = -not $PackageOnly

if (-not $PackageOnly) {
    $rel = Join-Path $Root 'dist\release'
    if (Test-Path $rel) { Remove-Item -Recurse -Force $rel }
}

Write-Host "==> 目标：windows/amd64  版本：$Version"

if ($buildPython) {
    Step "1/4 构建 Python 组件（$PyBuildName）"
    if (-not (Get-Command uv -ErrorAction SilentlyContinue)) { Die '未找到 uv，安装见 https://docs.astral.sh/uv/' }
    # Python 版本取源码 _version.py，独立于 Go 主程序版本。
    Push-Location (Join-Path $Root 'python')
    try {
        & uv sync
        if ($LASTEXITCODE -ne 0) { Die 'uv sync 失败' }
        if (Test-Path 'build\pyi') { Remove-Item -Recurse -Force 'build\pyi' }
        & uv run pyinstaller packaging/pyinstaller.spec --noconfirm `
            --distpath build/pyi/dist --workpath build/pyi/work
        if ($LASTEXITCODE -ne 0) { Die 'PyInstaller 失败' }
    }
    finally { Pop-Location }
    $pyOut = Join-Path $Root "python\build\pyi\dist\$PyBuildName"
    if (-not (Test-Path $pyOut)) { Die "PyInstaller 未产出 $pyOut" }
    Note "产物：python\build\pyi\dist\$PyBuildName"
}
else {
    Step '1/4 跳过 Python 组件（复用已有产物）'
}

if (Test-Path (Join-Path $Root 'tools\component.ps1')) {
    Step '2/4 生成组件包'
    & (Join-Path $Root 'tools\component.ps1') -Version $Version
    if ($LASTEXITCODE -ne 0) { Die 'component.ps1 失败' }
}
else {
    Step '2/4 无组件包（模板 A）'
}

if (Test-Path (Join-Path $Root 'tools\prebuild.ps1')) {
    Step '3/4 预构建钩子（tools\prebuild.ps1）'
    & (Join-Path $Root 'tools\prebuild.ps1') -Version $Version
    if ($LASTEXITCODE -ne 0) { Die 'prebuild.ps1 失败' }
}
else {
    Step '3/4 无预构建钩子'
}

if ($buildApp) {
    Step "4/4 构建 Go / Wails 应用（$Product）"
    if (-not (Get-Command wails3 -ErrorAction SilentlyContinue)) {
        Die '未找到 wails3 CLI，安装：go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0'
    }
    # v3 的版本号同时写入 wails\config.yml 与平台资源（macOS Info.plist /
    # Windows info.json + manifest），与 -ldflags 注入的是同一个版本号。
    $configYml = Join-Path $Root 'go\wails\config.yml'
    if (Test-Path $configYml) {
        $text = Get-Content $configYml -Raw
        $replacement = '${1}"' + $Version + '"'
        $text = [regex]::Replace($text, '(?m)^(  version: )"[^"]*"$', $replacement, 1)
        Set-Content -Path $configYml -Value $text -Encoding utf8 -NoNewline
    }
    $infoJson = Join-Path $Root 'go\wails\windows\info.json'
    if (Test-Path $infoJson) {
        $info = Get-Content $infoJson -Raw | ConvertFrom-Json
        if (-not $info.fixed) { $info | Add-Member -NotePropertyName fixed -NotePropertyValue ([pscustomobject]@{}) }
        $info.fixed | Add-Member -NotePropertyName file_version -NotePropertyValue $Version -Force
        $info.fixed | Add-Member -NotePropertyName product_version -NotePropertyValue $Version -Force
        foreach ($prop in $info.info.PSObject.Properties) {
            $prop.Value | Add-Member -NotePropertyName FileVersion -NotePropertyValue $Version -Force
            $prop.Value | Add-Member -NotePropertyName ProductVersion -NotePropertyValue $Version -Force
        }
        $info | ConvertTo-Json -Depth 8 | Set-Content -Path $infoJson -Encoding utf8
    }
    $manifestPath = Join-Path $Root 'go\wails\windows\wails.exe.manifest'
    if (Test-Path $manifestPath) {
        $text = Get-Content $manifestPath -Raw
        $replacement = '${1}' + $Version + '.0${2}'
        $text = [regex]::Replace($text, '(<assemblyIdentity[^>]*\bversion=")[^"]*(")', $replacement, 1)
        Set-Content -Path $manifestPath -Value $text -Encoding utf8 -NoNewline
    }

    Push-Location (Join-Path $Root 'go')
    try {
        $env:VERSION_ARG = $Version
        $env:TASK_TEMP_DIR = Join-Path $env:TEMP 'jabgrab-task'
        & wails3 task build
        if ($LASTEXITCODE -ne 0) { Die 'wails3 task build 失败' }
    }
    finally {
        Remove-Item Env:VERSION_ARG -ErrorAction SilentlyContinue
        Remove-Item Env:TASK_TEMP_DIR -ErrorAction SilentlyContinue
        Pop-Location
    }
    Note '产物：go\build\bin\'
}
else {
    Step '4/4 跳过 Go / Wails 构建（复用已有产物）'
}

Step '组装与归档'
# 用显式命名参数调用，不要 `& $pkg @arrayArgs`：数组 splatting 在 CI 的 pwsh 上
# 会把版本号当位置参数传给 package.ps1，四个仓库的 Windows 构建都栽在这一行，
# 报 A positional parameter cannot be found that accepts argument '0.x.y'。
$pkg = Join-Path $Root 'tools\package.ps1'
if ($Full) {
    & $pkg -Version $Version -Full
}
else {
    & $pkg -Version $Version
}
