param(
    [Parameter(Mandatory = $true)][ValidateSet('x64', 'arm64')][string] $Architecture,
    [Parameter(Mandatory = $true)][string] $Payload
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
Set-Location (Split-Path $PSScriptRoot -Parent)
$Payload = (Resolve-Path $Payload).Path

# Partner Center assigns the identity when the Listenbox name is reserved.
# Without it the package is only built and launched here, never uploaded.
$identity = @{
    Name = $env:MSIX_IDENTITY_NAME; Publisher = $env:MSIX_PUBLISHER; PublisherName = $env:MSIX_PUBLISHER_NAME
}
$configured = @($identity.Values | Where-Object { $_ }).Count
if ($configured -eq 0) {
    $identity = @{ Name = 'Listenbox.Validation'; Publisher = 'CN=Listenbox Validation'; PublisherName = 'Listenbox' }
} elseif ($configured -ne 3) {
    throw 'Set MSIX_IDENTITY_NAME, MSIX_PUBLISHER and MSIX_PUBLISHER_NAME together.'
}

$release = & node tools/release.mjs validate
if ($LASTEXITCODE -ne 0) { throw 'Invalid release identity.' }
# The Store reserves the fourth component, which is always 0 here.
$version = ($release | ConvertFrom-Json).windowsVersion

$hostArchitecture = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'x64' }
$sdk = Get-ChildItem "${env:ProgramFiles(x86)}/Windows Kits/10/bin/10.*/$hostArchitecture/makeappx.exe" |
    Sort-Object { [version]$_.Directory.Parent.Name } | Select-Object -Last 1
if (-not $sdk) { throw 'Install the Windows SDK packaging tools.' }
$makeappx = $sdk.FullName
$makepri = Join-Path $sdk.DirectoryName 'makepri.exe'

$output = New-Item -ItemType Directory -Force 'crates/desktop/dist/store'
$stage = Join-Path $output.FullName "stage-$Architecture"
if (Test-Path $stage) { Remove-Item -Recurse -Force $stage }
Copy-Item -Recurse $Payload $stage
# The Store updates its installs, so its package carries no WinSparkle.
Remove-Item (Join-Path $stage 'WinSparkle.dll'), (Join-Path $stage 'COPYING'), (Join-Path $stage 'COPYING.expat')
Copy-Item -Recurse tools/msix/Assets (Join-Path $stage 'Assets')

$manifest = Get-Content -Raw tools/msix/AppxManifest.xml
$values = $identity + @{ Version = $version; Architecture = $Architecture }
foreach ($key in $values.Keys) {
    $manifest = $manifest.Replace("{$key}", [Security.SecurityElement]::Escape($values[$key]))
}
[IO.File]::WriteAllText((Join-Path $stage 'AppxManifest.xml'), $manifest)

# The resource index resolves the unplated taskbar icons.
$priConfig = Join-Path $output.FullName 'priconfig.xml'
& $makepri createconfig /cf $priConfig /dq en-US /o
if ($LASTEXITCODE -ne 0) { throw 'Resource configuration failed.' }
[xml]$config = Get-Content -Raw $priConfig
$packaging = $config.resources.SelectSingleNode('packaging')
if ($packaging) { [void]$config.resources.RemoveChild($packaging) }
$config.Save($priConfig)
& $makepri new /pr $stage /cf $priConfig /mn (Join-Path $stage 'AppxManifest.xml') /of (Join-Path $stage 'resources.pri') /o
if ($LASTEXITCODE -ne 0) { throw 'Resource indexing failed.' }

$package = Join-Path $output.FullName "Listenbox-$version-$Architecture.msix"
& $makeappx pack /d $stage /p $package /o
if ($LASTEXITCODE -ne 0) { throw 'Store package validation failed.' }

# Prove the packaged app starts with package identity and keeps its profile in
# the package, on CI machines only: registering replaces any installed copy.
if (-not $env:CI) { return }
$setupProfile = Join-Path $env:LOCALAPPDATA 'Listenbox'
if (Test-Path $setupProfile) { throw 'The runner already has a Listenbox profile.' }
reg add 'HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\AppModelUnlock' /v AllowDevelopmentWithoutDevLicense /t REG_DWORD /d 1 /f
if ($LASTEXITCODE -ne 0) { throw 'Developer registration could not be enabled.' }
Add-AppxPackage -Register (Join-Path $stage 'AppxManifest.xml')
$installed = Get-AppxPackage -Name $identity.Name
if (-not $installed) { throw 'The Store package was not registered.' }
try {
    $diagnostics = Join-Path $env:LOCALAPPDATA "Packages/$($installed.PackageFamilyName)/LocalState/diagnostics"
    Start-Process explorer.exe "shell:AppsFolder\$($installed.PackageFamilyName)!Listenbox"
    $deadline = (Get-Date).AddSeconds(25)
    while (-not (Test-Path (Join-Path $diagnostics '*')) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 200 }
    if (-not (Test-Path (Join-Path $diagnostics '*'))) { throw 'The packaged app did not start with its package profile.' }
    if (Test-Path $setupProfile) { throw 'The packaged app wrote to the Setup profile.' }
} finally {
    Get-Process listenbox-desktop -ErrorAction SilentlyContinue | Stop-Process -Force
    Remove-AppxPackage $installed.PackageFullName
}
Write-Output "Verified Store package $package"
