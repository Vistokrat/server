# Only the public root goes into the test APK. The issuer key is discarded.
using namespace System.Security.Cryptography
using namespace System.Security.Cryptography.X509Certificates
function Initialize-TableIdentity([string]$Directory) {
    $file = Join-Path $Directory 'local-identity.json'
    if (Test-Path -LiteralPath $file) {
        $saved = Get-Content -LiteralPath $file -Raw | ConvertFrom-Json
        if ([datetime]::UtcNow.AddDays(1) -gt [datetime]$saved.expires) {
            throw 'Test identity expired. Create a fresh identity and rebuild both test APKs.'
        }
        return $saved
    }
    $issuerKey = [ECDsa]::Create([ECCurve+NamedCurves]::nistP256)
    $leafKey = [ECDsa]::Create([ECCurve+NamedCurves]::nistP256)
    $now = [DateTimeOffset]::UtcNow
    try {
        $authority = [CertificateRequest]::new('CN=Preferans development root', $issuerKey, [HashAlgorithmName]::SHA256)
        $authority.CertificateExtensions.Add([X509BasicConstraintsExtension]::new($true,$true,0,$true))
        $authority.CertificateExtensions.Add([X509KeyUsageExtension]::new([X509KeyUsageFlags]::KeyCertSign,$true))
        $issuer = $authority.CreateSelfSigned($now.AddHours(-2), $now.AddYears(2))
        $server = [CertificateRequest]::new('CN=127.0.0.1',$leafKey,[HashAlgorithmName]::SHA256)
        $server.CertificateExtensions.Add([X509BasicConstraintsExtension]::new($false,$false,0,$true))
        $server.CertificateExtensions.Add([X509KeyUsageExtension]::new([X509KeyUsageFlags]::DigitalSignature,$true))
        $usage = [OidCollection]::new()
        $null = $usage.Add([Oid]::new('1.3.6.1.5.5.7.3.1'))
        $server.CertificateExtensions.Add([X509EnhancedKeyUsageExtension]::new($usage,$false))
        $san = [SubjectAlternativeNameBuilder]::new()
        $san.AddIpAddress([Net.IPAddress]::Loopback)
        $server.CertificateExtensions.Add($san.Build())
        $leaf = $server.Create($issuer,$now.AddHours(-1),$now.AddDays(365),[RandomNumberGenerator]::GetBytes(16))
        $bytes = [Text.Encoding]::ASCII.GetBytes($leafKey.ExportPkcs8PrivateKeyPem())
        $sealed = [ProtectedData]::Protect($bytes,$null,[DataProtectionScope]::CurrentUser)
        $record = [pscustomobject]@{
            root=[Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes($issuer.ExportCertificatePem()))
            leaf=[Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes($leaf.ExportCertificatePem()))
            sealed=[Convert]::ToBase64String($sealed)
            expires=$leaf.NotAfter.ToUniversalTime().ToString('o')
        }
        $record | ConvertTo-Json | Out-File -LiteralPath $file -Encoding utf8 -NoClobber
        return $record
    } finally {
        if ($bytes) { [Array]::Clear($bytes) }
        $issuerKey.Dispose()
        $leafKey.Dispose()
        if ($issuer) { $issuer.Dispose() }
        if ($leaf) { $leaf.Dispose() }
    }
}

function Start-TableService([string]$Executable, $Identity) {
    $bytes=[ProtectedData]::Unprotect([Convert]::FromBase64String($Identity.sealed),$null,[DataProtectionScope]::CurrentUser)
    $launch=[Diagnostics.ProcessStartInfo]::new($Executable)
    $launch.UseShellExecute=$false
    $launch.RedirectStandardInput=$true
    $launch.StandardInputEncoding=[Text.ASCIIEncoding]::new()
    $launch.WindowStyle='Hidden'
    $proc=[Diagnostics.Process]::new()
    $proc.StartInfo=$launch
    try {
        if (!$proc.Start()) { throw 'Could not launch the local table' }
        $proc.StandardInput.WriteLine($Identity.leaf)
        $proc.StandardInput.WriteLine([Convert]::ToBase64String($bytes))
        [Array]::Clear($bytes)
        $stop = Join-Path (Split-Path $Executable) "stop-$($proc.Id)"
        Write-Output "Local table PID $($proc.Id). To stop it, create $stop"
        while (!$proc.WaitForExit(800)) {
            if (Test-Path -LiteralPath $stop -PathType Leaf) {
                $proc.StandardInput.WriteLine('stop')
                $proc.StandardInput.Close()
                if (!$proc.WaitForExit(15000)) { throw 'Local table did not exit' }
            }
        }
        if ($proc.ExitCode -ne 0) { throw "Local server exited with code $($proc.ExitCode)" }
    } finally {
        [Array]::Clear($bytes)
        if ($proc.Id -and !$proc.HasExited) { $proc.StandardInput.Close() }
        $proc.Dispose()
    }
}
