$ErrorActionPreference='Stop'
$root=[IO.Path]::GetFullPath("$PSScriptRoot/../../.runtime/pref-go")
$filename='go1.27.5.windows-amd64.zip'
$hash='d32fac0b088b92c35df5c230fd5e8a71f3b68c5196c5c53dd349cbcb989e1847'
New-Item $root -ItemType Directory -Force | Out-Null
if(Test-Path "$root/go"){throw 'Go directory already present'}
if(!(Test-Path "$root/$filename")){Invoke-WebRequest -Uri "https://go.dev/dl/$filename" -OutFile "$root/$filename" -TimeoutSec 180}
if((Get-FileHash "$root/$filename").Hash -ne $hash){throw 'Wrong archive SHA-256'}
[System.IO.Compression.ZipFile]::ExtractToDirectory("$root/$filename",$root)
$original = @{}
foreach ($key in 'GOENV','GOTOOLCHAIN','GOPATH','GOCACHE','APPDATA','LOCALAPPDATA') {
    $original[$key] = [Environment]::GetEnvironmentVariable($key,'Process')
}
try {
    $env:GOENV='off';$env:GOTOOLCHAIN='local';$env:GOPATH="$root/path";$env:GOCACHE="$root/cache";$env:APPDATA="$root/app";$env:LOCALAPPDATA="$root/app"
    & "$root/go/bin/go.exe" version
    if ($LASTEXITCODE) { throw 'Go version check failed' }
} finally {
    foreach ($key in $original.Keys) { [Environment]::SetEnvironmentVariable($key,$original[$key],'Process') }
}
