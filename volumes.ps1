$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$items = @(foreach ($v in (Get-Volume | Where-Object { $_.DriveLetter -and $_.DriveType -eq 'Removable' })) {
    $part = Get-Partition -DriveLetter $v.DriveLetter -ErrorAction SilentlyContinue
    if (!$part -or $part.IsBoot -or $part.IsSystem -or $part.IsReadOnly) { continue }
    $disk = Get-Disk -Number $part.DiskNumber -ErrorAction SilentlyContinue
    if (!$disk -or $disk.BusType -ne 'USB' -or $disk.IsBoot -or $disk.IsSystem -or $disk.IsReadOnly -or !$v.UniqueId) { continue }
    [pscustomobject]@{
        Drive=([string]$v.DriveLetter + ':'); Label=[string]$v.FileSystemLabel; FS=[string]$v.FileSystem
        Size=[long]$v.Size; Free=[long]$v.SizeRemaining; Unique=[string]$v.UniqueId
    }
})
ConvertTo-Json -InputObject $items -Depth 3 -Compress
