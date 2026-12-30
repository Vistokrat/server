[CmdletBinding()]
param([ValidateSet("test","serve","identity")][string]$Mode = "test")
$ErrorActionPreference = 'Stop'
if ($Mode -ne 'identity') {
    $tag = (Get-Content -LiteralPath "$PSScriptRoot/engine.rev" -Raw).TrimEnd("`r", "`n")
    $metadata = & cargo metadata --manifest-path "$PSScriptRoot/../engine/Cargo.toml" --locked --offline --format-version 1 --no-deps
    if ($LASTEXITCODE) { throw 'Could not read the Rust engine manifest' }
    $packages = ($metadata | ConvertFrom-Json).packages
    if ($tag -cnotmatch '^v[0-9]+\.[0-9]+\.[0-9]+(\+[1-9][0-9]*)?$' -or $packages.Count -ne 1 -or
        $packages[0].name -cne 'preferans_engine' -or "v$($packages[0].version)" -cne $tag) {
        throw 'Engine package does not match server/engine.rev'
    }
}
$runtime = [IO.Path]::GetFullPath("$PSScriptRoot/../../.runtime/pref-go")
$go = "$runtime/go/bin/go.exe"
if (!(Test-Path -LiteralPath $go)) { throw "Local Go missing. Run server/install.ps1 first." }
if ($Mode -in 'serve','identity') {
    . "$PSScriptRoot/scripts/identity.ps1"
    $identity=Initialize-TableIdentity $runtime
    if ($Mode -eq 'identity') {
        @{PREF_ONLINE_ROOT=$identity.root} | ConvertTo-Json | Set-Content "$runtime/online-public.json" -Encoding utf8
        Write-Output 'Local HTTPS identity ready for Android test build'
        return
    }
}
$original = @{}
foreach ($key in 'GOENV','GOTOOLCHAIN','GOPROXY','GOWORK','GOCACHE','GOPATH','CGO_ENABLED','TABLE_TMP','TABLE_DATA','TABLE_ENGINE','APPDATA','LOCALAPPDATA','TMP','TEMP','CARGO_TARGET_DIR') {
    $original[$key] = [Environment]::GetEnvironmentVariable($key,'Process')
}
Push-Location $PSScriptRoot
try {
    $env:GOENV='off'
    $env:GOTOOLCHAIN='local'
    $env:GOPROXY='off'
    $env:GOWORK='off'
    $env:GOCACHE="$runtime/cache"
    $env:GOPATH="$runtime/path"
    $env:CGO_ENABLED='0'
    $env:TABLE_TMP="$runtime/sessions"
    $env:TABLE_DATA=if ($Mode -eq "serve") { "$runtime/players" } else { $null }
    New-Item -ItemType Directory -Force $env:TABLE_TMP | Out-Null
    $env:CARGO_TARGET_DIR = (Resolve-Path ../engine).Path + '\target'
    & cargo build --manifest-path ../engine/Cargo.toml --locked --offline --bin room
    if ($LASTEXITCODE) { throw "Rust server bridge build failed" }
    $env:TABLE_ENGINE=(Resolve-Path ../engine/target/debug/room.exe).Path
    $env:APPDATA="$runtime/app"
    $env:LOCALAPPDATA="$runtime/app"
    $env:TMP="$runtime/sessions"
    $env:TEMP=$env:TMP
    & $go version
    if ($LASTEXITCODE) { throw "Go not available" }
    if ($Mode -eq "test") {
        & $go vet ./...
        if ($LASTEXITCODE) { throw "Go vet failed" }
        & $go test -count=1 -v -timeout 120s ./...
    } else {
        & $go build -o "$runtime/table.exe" ./cmd/table
        if ($LASTEXITCODE) { throw "Go build failed" }
        Start-TableService "$runtime/table.exe" $identity
    }
    if ($LASTEXITCODE) { throw "Table $Mode failed" }
} finally {
    foreach ($key in $original.Keys) { [Environment]::SetEnvironmentVariable($key,$original[$key],'Process') }
    Pop-Location
}
