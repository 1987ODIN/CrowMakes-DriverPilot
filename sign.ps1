$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$sig = Get-AuthenticodeSignature -LiteralPath $env:CROWMAKES_VERIFY_FILE
if ($sig.Status -ne 'Valid' -or !$sig.SignerCertificate) { throw ("Signature status " + $sig.Status) }
$sig.SignerCertificate.GetNameInfo([System.Security.Cryptography.X509Certificates.X509NameType]::SimpleName,$false)
