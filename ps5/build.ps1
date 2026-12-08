$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot
$Sdk = Join-Path $Root ".tools\ps5-payload-sdk"
$Dist = Join-Path $Root "dist"

$PortableClang = Get-ChildItem -Path (Join-Path $Root ".tools") -Directory -Filter "llvm-mingw*" -ErrorAction SilentlyContinue | Select-Object -First 1
if ($PortableClang) {
    $env:PATH = (Join-Path $PortableClang.FullName "bin") + ";" + $env:PATH
}

if (-not (Get-Command clang -ErrorAction SilentlyContinue)) {
    throw "clang.exe not found in PATH or .tools\llvm-mingw*\bin"
}
if (-not (Get-Command ld.lld -ErrorAction SilentlyContinue)) {
    throw "ld.lld.exe not found in PATH or .tools\llvm-mingw*\bin"
}

New-Item -ItemType Directory -Force -Path $Dist | Out-Null
$ObjFile = Join-Path $Dist "vi_spotify.o"
$OutElf  = Join-Path $Dist "vi-spotify.elf"
$Src     = Join-Path $PSScriptRoot "vi_spotify.c"
$LdScript = Join-Path $Sdk "ldscripts\elf_x86_64.x"
$Crt1    = Join-Path $Sdk "target\lib\crt1.o"

Write-Host "1/2 Compiling $Src -> $ObjFile ..."
& clang `
    -target x86_64-sie-ps5 `
    -fvisibility-nodllstorageclass=default `
    -isysroot $Sdk `
    -isystem (Join-Path $Sdk "target\include") `
    -fno-stack-protector -fno-plt -femulated-tls `
    -Wall -Wextra -O2 `
    -c $Src -o $ObjFile
if ($LASTEXITCODE -ne 0) {
    throw "Compile failed with exit code $LASTEXITCODE"
}

Write-Host "2/2 Linking $OutElf ..."
& ld.lld `
    -m elf_x86_64 -pie `
    "-T$LdScript" `
    --eh-frame-hdr `
    -z max-page-size=0x4000 `
    -mllvm -emulated-tls `
    --hash-style=gnu `
    -L (Join-Path $Sdk "target\lib") `
    -L (Join-Path $Sdk "target\user\homebrew\lib") `
    $ObjFile $Crt1 `
    -lc -lkernel_web -lSceLibcInternal -lSceNet `
    -o $OutElf
if ($LASTEXITCODE -ne 0) {
    throw "Link failed with exit code $LASTEXITCODE"
}

Remove-Item -Force $ObjFile -ErrorAction SilentlyContinue
Get-Item $OutElf | Select-Object Name, Length, LastWriteTime
