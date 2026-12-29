[CmdletBinding()]
param([ValidateRange(1,999)][int]$BuildNumber)
$ErrorActionPreference = 'Stop'
$runtime = [IO.Path]::GetFullPath("$PSScriptRoot/../../.runtime/pref-go")
$destination = [IO.Path]::GetFullPath("$PSScriptRoot/../../.runtime/pref-online/build")
New-Item $destination -ItemType Directory -Force | Out-Null
& pwsh -NoProfile -File "$PSScriptRoot/run.ps1" -Mode identity
if ($LASTEXITCODE) { throw 'Could not load the local public certificate' }
$mobile = [IO.Path]::GetFullPath("$PSScriptRoot/../mobile")
$buildArgs = @('--config', "$runtime/online-public.json")
if ($PSBoundParameters.ContainsKey('BuildNumber')) {
    $buildArgs += @('--build-number', $BuildNumber)
}
& python -B "$mobile/tool/build_local.py" @buildArgs
if ($LASTEXITCODE) { throw 'Android build failed' }
foreach ($abi in 'x86_64','arm64-v8a') {
    Copy-Item -LiteralPath "$mobile/build/local-apks/app-local-$abi-release.apk" -Destination "$destination/Preferans-online-$abi.apk"
}
Write-Output "Test builds in $destination"
