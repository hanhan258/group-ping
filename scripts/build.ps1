# Cross-compile server and agents into dist/ (Windows PowerShell)
$ErrorActionPreference = "Stop"
Set-Location (Split-Path $PSScriptRoot -Parent)

$version = (git describe --tags --always --dirty 2>$null)
if (-not $version) { $version = "dev" }
$ldflags = "-s -w -X github.com/hanhan258/group-ping/internal/version.Version=$version"
New-Item -ItemType Directory -Force dist | Out-Null

$env:CGO_ENABLED = "0"
$env:GOMIPS = "softfloat"
$env:GOARM = "7"

$targets = @(
  "linux/amd64", "linux/arm64", "linux/arm", "linux/386", "linux/mips", "linux/mipsle",
  "linux/riscv64", "darwin/amd64", "darwin/arm64", "windows/amd64", "freebsd/amd64"
)
foreach ($t in $targets) {
  $os, $arch = $t.Split("/")
  $env:GOOS = $os; $env:GOARCH = $arch
  $ext = if ($os -eq "windows") { ".exe" } else { "" }
  Write-Host "build agent $t"
  go build -trimpath -ldflags $ldflags -o "dist/group-ping-agent-$os-$arch$ext" ./cmd/agent
  if ($LASTEXITCODE -ne 0) { throw "build failed: $t" }
}

# server for the host platform and linux/amd64
Remove-Item Env:GOOS, Env:GOARCH
go build -trimpath -ldflags $ldflags -o "dist/group-ping-server.exe" ./cmd/server
$env:GOOS = "linux"; $env:GOARCH = "amd64"
go build -trimpath -ldflags $ldflags -o "dist/group-ping-server-linux-amd64" ./cmd/server
Write-Host "done -> dist/"
