$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
Import-Module -Name ($PSHOME + '\Modules\Microsoft.PowerShell.Security\Microsoft.PowerShell.Security.psd1') -ErrorAction Stop
$sig = Microsoft.PowerShell.Security\Get-AuthenticodeSignature -LiteralPath $env:CROWMAKES_VERIFY_FILE
if ($sig.Status -ne 'Valid' -or !$sig.SignerCertificate) { throw ("Signature status " + $sig.Status) }
$sig.SignerCertificate.GetNameInfo([System.Security.Cryptography.X509Certificates.X509NameType]::SimpleName,$false)
