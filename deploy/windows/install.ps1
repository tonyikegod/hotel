<#
  Installs the HMS hotel server on a Windows PC at the hotel.
  Run in PowerShell as Administrator from C:\HMS:

    .\install.ps1 -CloudUrl https://hms.example.com -PairCode ABCD-EFGH
    .\install.ps1 -CloudUrl https://hms.example.com -PairCode ABCD-EFGH -Restore   # replacing a dead PC

  The pairing code comes from signup or from the owner dashboard (Settings > Hotel computer).
#>
param(
  [Parameter(Mandatory = $true)][string]$CloudUrl,
  [Parameter(Mandatory = $true)][string]$PairCode,
  [switch]$Restore,
  [int]$Port = 8080,
  [switch]$KeepSleepSettings
)
$ErrorActionPreference = "Stop"
$base = $PSScriptRoot
foreach ($f in "hms.exe", "hms-service.exe", "hms-service.xml") {
  if (-not (Test-Path (Join-Path $base $f))) { throw "Missing $f in $base" }
}
if (-not ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole(
    [Security.Principal.WindowsBuiltInRole]::Administrator)) { throw "Run PowerShell as Administrator." }

Write-Host "1/4 Pairing this computer with $CloudUrl ..."
$hmsArgs = @("edge", "-data", (Join-Path $base "data"), "-cloud", $CloudUrl, "-pair", $PairCode, "-setup-only")
if ($Restore) { $hmsArgs += "-restore" }
& (Join-Path $base "hms.exe") @hmsArgs
if ($LASTEXITCODE -ne 0) { throw "Pairing failed (see message above)." }

if ($Port -ne 8080) {
  (Get-Content (Join-Path $base "hms-service.xml")) -replace "-listen :8080", "-listen :$Port" |
    Set-Content (Join-Path $base "hms-service.xml")
}

Write-Host "2/4 Allowing staff devices on the hotel network to connect (port $Port) ..."
Get-NetFirewallRule -DisplayName "HMS local discovery" -ErrorAction SilentlyContinue | Remove-NetFirewallRule
New-NetFirewallRule -DisplayName "HMS local discovery" -Direction Inbound -Protocol UDP -LocalPort 5353 -RemoteAddress LocalSubnet -Action Allow -Profile Private,Domain | Out-Null
Get-NetFirewallRule -DisplayName "HMS hotel server" -ErrorAction SilentlyContinue | Remove-NetFirewallRule
New-NetFirewallRule -DisplayName "HMS hotel server" -Direction Inbound -Protocol TCP -LocalPort $Port `
  -Action Allow -Profile Private,Domain | Out-Null

if (-not $KeepSleepSettings) {
  Write-Host "3/4 Stopping the PC from sleeping (online booking needs it awake) ..."
  powercfg /change standby-timeout-ac 0
  powercfg /change hibernate-timeout-ac 0
} else { Write-Host "3/4 Leaving sleep settings unchanged." }

Write-Host "4/4 Installing and starting the HMS service ..."
& (Join-Path $base "hms-service.exe") install
& (Join-Path $base "hms-service.exe") start

$ip = (Get-NetIPAddress -AddressFamily IPv4 | Where-Object { $_.PrefixOrigin -in "Dhcp","Manual" -and $_.IPAddress -notlike "169.*" } |
  Select-Object -First 1).IPAddress
Write-Host ""
Write-Host "Done. Staff open:  http://$($ip):$Port   (or http://localhost:$Port on this PC)"
Write-Host "Give this PC a fixed IP address in the router so staff bookmarks keep working."

$desktop = [Environment]::GetFolderPath('CommonDesktopDirectory')
$shortcut = Join-Path $desktop 'Open hotel system.url'
Set-Content -Path $shortcut -Encoding Ascii -Value @(
  '[InternetShortcut]'
  "URL=http://localhost:$Port/"
)
