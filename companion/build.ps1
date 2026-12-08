$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot
$GoBin = Join-Path $Root ".tools\go\bin\go.exe"
$Dist = Join-Path $Root "dist"
$ElfSrc = Join-Path $Dist "vi-spotify.elf"
$ElfEmbed = Join-Path $PSScriptRoot "assets\vi-spotify.elf"

if (-not (Test-Path $GoBin)) {
    $GoCmd = Get-Command go -ErrorAction SilentlyContinue
    if (-not $GoCmd) { throw "go.exe not found in .tools\go\bin or PATH" }
    $GoBin = $GoCmd.Source
}

if (-not (Test-Path $ElfSrc)) {
    Write-Host "dist\vi-spotify.elf not found, building PS5 payload first..."
    & (Join-Path $Root "ps5\build.ps1")
}
if (-not (Test-Path $ElfSrc)) {
    throw "Missing $ElfSrc"
}

New-Item -ItemType Directory -Force -Path $Dist | Out-Null
New-Item -ItemType Directory -Force -Path (Split-Path -Parent $ElfEmbed) | Out-Null
Copy-Item -Force $ElfSrc $ElfEmbed

$Windres = Join-Path $Root ".tools\llvm-mingw-20261202-ucrt-x86_64\bin\llvm-windres.exe"
$RcFile = Join-Path $PSScriptRoot "app.rc"
$SysoFile = Join-Path $PSScriptRoot "resource_windows_amd64.syso"
if ((Test-Path $Windres) -and (Test-Path $RcFile)) {
    Write-Host "Embedding Windows app icon into $SysoFile ..."
    & $Windres -i $RcFile -o $SysoFile -O coff --target=pe-x86-64
    if ($LASTEXITCODE -ne 0) { throw "llvm-windres failed" }
}

$GuiExe = Join-Path $Dist "GTA6-Spotify-Radio.exe"
$CliExe = Join-Path $Dist "gta6-spotify-companion.exe"

Push-Location $PSScriptRoot
try {
    $env:CGO_ENABLED = "0"
    $env:GOCACHE = Join-Path $Root ".tools\gocache"
    $env:GOPATH = Join-Path $Root ".tools\gopath"

    Write-Host "Running Go tests..."
    & $GoBin test -v ./...
    if ($LASTEXITCODE -ne 0) { throw "go test failed" }

    Write-Host "Building single-file GUI app $GuiExe ..."
    & $GoBin build -ldflags "-s -w -H=windowsgui" -o $GuiExe .
    if ($LASTEXITCODE -ne 0) { throw "go build GUI failed" }

    Write-Host "Building CLI binary $CliExe ..."
    & $GoBin build -ldflags "-s -w" -o $CliExe .
    if ($LASTEXITCODE -ne 0) { throw "go build CLI failed" }
} finally {
    Pop-Location
}

Get-Item $GuiExe, $CliExe | Select-Object Name, Length, LastWriteTime
