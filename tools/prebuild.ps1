$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
Set-Content -Path (Join-Path $root 'go/internal/component/manifest_builtin.json') -Value '{"schema":1,"components":{}}' -Encoding utf8
