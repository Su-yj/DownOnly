$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location $Root

Write-Host "building downonly..."
go build -ldflags="-s -w" -o downonly.exe .

New-Item -ItemType Directory -Force -Path "data\plugins" | Out-Null
if (Test-Path "plugins") {
  Get-ChildItem "plugins" -Directory | ForEach-Object {
    $name = $_.Name
    $dir = $_.FullName
    $out = Join-Path $Root "data\plugins\$name.exe"
    $goFiles = Get-ChildItem $dir -Filter *.go -ErrorAction SilentlyContinue
    if ((Test-Path (Join-Path $dir "go.mod")) -or $goFiles) {
      Write-Host "building plugin $name..."
      go build -ldflags="-s -w" -o $out $dir
    } elseif (Test-Path (Join-Path $dir "build.ps1")) {
      Write-Host "building plugin $name via build.ps1..."
      $env:PLUGIN_OUT = $out
      $env:PLUGIN_NAME = $name
      & (Join-Path $dir "build.ps1")
    }
  }
}

Write-Host "done: $Root\downonly.exe"
