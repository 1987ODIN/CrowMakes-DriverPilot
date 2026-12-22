$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$board = Get-CimInstance Win32_BaseBoard | Select-Object -First 1
$os = Get-CimInstance Win32_OperatingSystem
$bios = Get-CimInstance Win32_BIOS
$cpu = Get-CimInstance Win32_Processor | Select-Object -First 1
$attached = @{}
foreach ($item in (Get-CimInstance Win32_PnPEntity -Property DeviceID,Name,HardwareID,CompatibleID,PNPClass,Present,ConfigManagerErrorCode)) {
    if (!$item.DeviceID -or $item.Present -eq $false) { continue }
    if ($item.PNPClass -in 'Net','MEDIA','Bluetooth','Display','System','SoftwareComponent' -or $item.ConfigManagerErrorCode -eq 28) {
        $attached[$item.DeviceID] = $item
    }
}
$drivers = @{}
foreach ($d in (Get-CimInstance Win32_PnPSignedDriver -Property DeviceName,DeviceID,DriverVersion,DriverProviderName,InfName,DeviceClass)) {
    if ($d.DeviceID -and $attached.ContainsKey($d.DeviceID)) { $drivers[$d.DeviceID] = $d }
}
if ($attached.Count -eq 0 -or $drivers.Count -eq 0) { throw 'Device inventory unavailable' }
$hardware = @(foreach ($item in $attached.Values) {
    $driver = $drivers[$item.DeviceID]
    $name = $driver.DeviceName
    if (!$name) { $name = $item.Name }
    # Windows can put the exact PCI vendor/device pair (and its revision)
    # in CompatibleID. Never use a class-only or vendor-only match.
    $ids = @($item.HardwareID | Where-Object { $_ -is [string] -and $_ -match '^(PCI|USB|ACPI|INTELAUDIO|HDAUDIO)\\' })
    foreach ($candidate in $item.CompatibleID) {
        if ($candidate -match '^PCI\\VEN_[0-9A-F]{4}&DEV_[0-9A-F]{4}(&REV_[0-9A-F]{2})?$' -and $candidate -notin $ids) {
            $ids += $candidate
        }
    }
    [pscustomobject]@{
        Name=[string]$name
        Class=[string]$item.PNPClass
        Code=[int]$item.ConfigManagerErrorCode
        IDs=$ids
        Inf=[string]$driver.InfName
        Version=[string]$driver.DriverVersion
        Provider=[string]$driver.DriverProviderName
    }
})
$reg = @('HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*','HKLM:\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\*')
$software = @(foreach ($pkg in (Get-ItemProperty -Path $reg -ErrorAction SilentlyContinue)) {
    if ($pkg.DisplayName -match '^Intel.*(Management Engine Components|Chipset Device Software|Dynamic Tuning Technology)') {
        [pscustomobject]@{Name=[string]$pkg.DisplayName; Version=[string]$pkg.DisplayVersion}
    }
})
[pscustomobject]@{
    Board=[string]$board.Product; Maker=[string]$board.Manufacturer; Arch=[string]$env:PROCESSOR_ARCHITECTURE
    BIOS=[string]$bios.SMBIOSBIOSVersion; CPU=[string]$cpu.Name
    OS=[string]$os.Caption; Build=[int]$os.BuildNumber
    Devices=$hardware; Packages=$software
    Radeon=[string](Get-ItemProperty -LiteralPath 'HKLM:\SOFTWARE\AMD\CN' -Name RadeonSoftwareVersion -ErrorAction SilentlyContinue).RadeonSoftwareVersion
} | ConvertTo-Json -Depth 6 -Compress
