<#
  Makes GHMS-Setup.exe on a Windows build machine (T240):

    pwsh deploy/windows/build-setup.ps1 -Hms dist\hms.exe -Build 12 -Out dist

  -Hms is the hms.exe that is signed for updates: it goes in as it is.
  The two tools are downloaded here, from their makers, at a fixed version
  and only used if they are exactly the files written down below. A hotel's
  computer downloads nothing.

  To sign the setup file for Windows, set WINDOWS_CERTIFICATE (a .pfx file in
  base64) and WINDOWS_CERTIFICATE_PASSWORD in the environment. Without them
  the file is made all the same, and says that it is unsigned.
#>
param(
  [Parameter(Mandatory = $true)][string]$Hms,
  [Parameter(Mandatory = $true)][uint64]$Build,
  [string]$Out = "dist",
  [string]$Cloud = "https://ghms.ng",
  [int]$Letters = 0 # tests only: 14 or 18, as large as a screen at 150 or 200% shows it
)
$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"

$InnoVersion = "6.7.1"
$InnoUrl = "https://github.com/jrsoftware/issrc/releases/download/is-6_7_1/innosetup-6.7.1.exe"
$InnoSha = "4d11e8050b6185e0d49bd9e8cc661a7a59f44959a621d31d11033124c4e8a7b0"
$WinSwVersion = "2.12.0"
$WinSwUrl = "https://github.com/winsw/winsw/releases/download/v2.12.0/WinSW-x64.exe"
$WinSwSha = "05b82d46ad331cc16bdc00de5c6332c1ef818df8ceefcd49c726553209b3a0da"

$tools = Join-Path ([IO.Path]::GetTempPath()) "ghms-setup-tools"
New-Item -ItemType Directory -Force $tools, $Out | Out-Null

function Get-Checked([string]$Url, [string]$Sha, [string]$Name) {
  $file = Join-Path $tools $Name
  if (-not (Test-Path $file)) {
    Invoke-WebRequest -Uri $Url -OutFile $file -MaximumRetryCount 4 -RetryIntervalSec 10
  }
  $got = (Get-FileHash $file -Algorithm SHA256).Hash.ToLower()
  if ($got -ne $Sha) {
    Remove-Item $file
    throw "$Name is not the file we checked: its SHA-256 is $got, not $Sha"
  }
  $file
}

$winsw = Get-Checked $WinSwUrl $WinSwSha "WinSW-x64-$WinSwVersion.exe"
$inno = Join-Path $tools "inno-$InnoVersion"
$iscc = Join-Path $inno "ISCC.exe"
if (-not (Test-Path $iscc)) {
  $installer = Get-Checked $InnoUrl $InnoSha "innosetup-$InnoVersion.exe"
  $p = Start-Process $installer -ArgumentList "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/CURRENTUSER", "/NOICONS", "/DIR=`"$inno`"" -Wait -PassThru
  if ($p.ExitCode -ne 0) { throw "Inno Setup did not install ($($p.ExitCode))" }
}

$Hms = (Resolve-Path $Hms).Path
$Out = (Resolve-Path $Out).Path
$more = @()
if ($Letters) { $more += "/DScale=$Letters" }
& $iscc /Qp @more "/DHmsExe=$Hms" "/DWinSW=$winsw" "/DBuild=$Build" "/DCloud=$Cloud" "/O$Out" (Join-Path $PSScriptRoot "GHMS.iss")
if ($LASTEXITCODE -ne 0) { throw "the setup file was not made" }
$setup = Join-Path $Out "GHMS-Setup.exe"

if ($env:WINDOWS_CERTIFICATE) {
  $pfx = Join-Path $tools "certificate.pfx"
  try {
    [IO.File]::WriteAllBytes($pfx, [Convert]::FromBase64String($env:WINDOWS_CERTIFICATE))
    $password = ConvertTo-SecureString $env:WINDOWS_CERTIFICATE_PASSWORD -AsPlainText -Force
    $cert = Get-PfxCertificate -FilePath $pfx -Password $password
    $done = Set-AuthenticodeSignature $setup -Certificate $cert -HashAlgorithm SHA256 -IncludeChain All -TimestampServer "http://timestamp.digicert.com"
    if ($done.Status -ne "Valid") { throw "Windows does not accept the signature: $($done.StatusMessage)" }
    Write-Host "Signed for Windows by $($cert.Subject)"
  } finally {
    Remove-Item $pfx -Force -ErrorAction SilentlyContinue
  }
} else {
  $said = "GHMS-Setup.exe is NOT signed for Windows. It works, but Windows will warn people who open it (SmartScreen: 'Windows protected your PC')."
  Write-Host "::warning::$said"
  if ($env:GITHUB_STEP_SUMMARY) { Add-Content $env:GITHUB_STEP_SUMMARY $said }
}
Write-Host ("GHMS-Setup.exe, build {0}: {1:N1} MB" -f $Build, ((Get-Item $setup).Length / 1MB))
