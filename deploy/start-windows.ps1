# PowerShell launcher for skill-wiki-mcp on Windows
$ErrorActionPreference = "Stop"

$RootDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$ExePath = Join-Path $RootDir "skill-wiki-mcp.exe"
if (-not (Test-Path $ExePath)) {
    $ExePath = Join-Path (Split-Path -Parent $RootDir) "skill-wiki-mcp.exe"
}

$ConfigPath = Join-Path $RootDir "config.yaml"
if (-not (Test-Path $ConfigPath)) {
    $ExamplePath = Join-Path $RootDir "config.example.yaml"
    Copy-Item $ExamplePath $ConfigPath
    (Get-Content $ConfigPath) -replace '/var/lib/skill-wiki-mcp', './data' | Set-Content $ConfigPath
    Write-Host "Created $ConfigPath from config.example.yaml. Please configure auth.tokens before production use."
}

& $ExePath -config $ConfigPath
