$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot
$Tools = Join-Path $Root ".tools"
$Dist = Join-Path $Root "dist"
$GoBin = Join-Path $Tools "go\bin\go.exe"
$SrcDir = Join-Path $Tools "go-librespot-0.10.7"
$UcrtDir = Join-Path $Tools "ucrt64"
$LlvmDir = (Get-ChildItem -Path $Tools -Directory -Filter "llvm-mingw*" | Select-Object -First 1).FullName

if (-not (Test-Path $GoBin)) { throw "go.exe not found at $GoBin" }
if (-not (Test-Path $SrcDir)) { throw "go-librespot source not found at $SrcDir" }
if (-not $LlvmDir) { throw "llvm-mingw not found in $Tools" }

# Force static linking of libogg / libvorbis / libFLAC / libmpg123 so go-librespot.exe needs ZERO extra DLLs
$libDir = Join-Path $UcrtDir "lib"
foreach ($dllA in @("libogg.dll.a", "libvorbis.dll.a", "libvorbisfile.dll.a", "libvorbisenc.dll.a", "libFLAC.dll.a", "libmpg123.dll.a")) {
    $p = Join-Path $libDir $dllA
    if (Test-Path $p) { Rename-Item -Path $p -NewName "$dllA.unused" -Force }
}

# Rewrite prefix=/ucrt64 in .pc files to absolute path with forward slashes
$ucrtSlash = $UcrtDir.Replace("\", "/")
foreach ($pc in Get-ChildItem (Join-Path $libDir "pkgconfig\*.pc")) {
    $txt = Get-Content $pc.FullName -Raw
    $txt = $txt -replace "prefix=/ucrt64", "prefix=$ucrtSlash"
    Set-Content -Path $pc.FullName -Value $txt -NoNewline
}

$env:PATH = (Join-Path $LlvmDir "bin") + ";" + (Join-Path $UcrtDir "bin") + ";" + $env:PATH
$env:CC = (Join-Path $LlvmDir "bin\x86_64-w64-mingw32-gcc.exe").Replace("\", "/")
$env:CGO_ENABLED = "1"
$env:PKG_CONFIG = (Join-Path $UcrtDir "bin\pkg-config.exe").Replace("\", "/")
$env:PKG_CONFIG_PATH = (Join-Path $libDir "pkgconfig").Replace("\", "/")
$env:CGO_CFLAGS = "-I$ucrtSlash/include -DFLAC__NO_DLL"
$env:CGO_LDFLAGS = "-L$ucrtSlash/lib -lshlwapi"
$env:GOCACHE = Join-Path $Tools "gocache"
$env:GOPATH = Join-Path $Tools "gopath"

New-Item -ItemType Directory -Force -Path $Dist | Out-Null
$OutExe = Join-Path $Dist "go-librespot.exe"

Push-Location $SrcDir
try {
    Write-Host "Building $OutExe (static libogg/libvorbis/libFLAC/libmpg123 + Windows TCP pipe)..."
    & $GoBin build -ldflags "-s -w" -o $OutExe ./cmd/daemon
    if ($LASTEXITCODE -ne 0) { throw "go build failed with exit code $LASTEXITCODE" }
} finally {
    Pop-Location
}

Get-Item $OutExe | Select-Object Name, Length, LastWriteTime
