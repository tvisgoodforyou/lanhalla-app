# Makes the package for the Microsoft Store from a folder with the built programs.
# The Store signs it, so it has no signature here.
param(
  [Parameter(Mandatory)] [string] $From,     # the folder with the version for the zip
  [Parameter(Mandatory)] [string] $Version,  # such as 1.3.0
  [Parameter(Mandatory)] [string] $Out       # the .msix
)
$ErrorActionPreference = 'Stop'
$sdk = Get-ChildItem 'C:\Program Files (x86)\Windows Kits\10\bin\10.*\x64\makeappx.exe' |
  Sort-Object { [version] $_.Directory.Parent.Name } | Select-Object -Last 1
$kit = $sdk.DirectoryName
$work = Join-Path ([IO.Path]::GetTempPath()) ('lanhalla-' + [guid]::NewGuid())
$root = Join-Path $work 'package'
New-Item -ItemType Directory "$root\spelbeeld", "$root\tunnel", "$root\images" | Out-Null

$id = Get-Content "$PSScriptRoot\identity.json" -Raw | ConvertFrom-Json
Copy-Item "$From\LICENCES.txt" $root
# This one knows its place in the Store, so it shows players the button for it.
Push-Location (Split-Path $PSScriptRoot)
go build -trimpath -ldflags "-s -w -X main.version=$Version" -o "$root\lanhalla.exe" . | Out-Host
$built = $LASTEXITCODE
Pop-Location
if ($built) { throw 'go build failed' }
Copy-Item "$From\spelbeeld\*" "$root\spelbeeld"
Copy-Item "$From\tunnel\*" "$root\tunnel"
Copy-Item "$PSScriptRoot\images\*.png" "$root\images"

$manifest = Get-Content "$PSScriptRoot\AppxManifest.xml" -Raw
$values = @{ NAME = $id.name; PUBLISHER = $id.publisher; PUBLISHERNAME = $id.publisherName; VERSION = "$Version.0" }
foreach ($k in $values.Keys) { $manifest = $manifest.Replace("@$k@", [Security.SecurityElement]::Escape($values[$k])) }
Set-Content "$root\AppxManifest.xml" $manifest -Encoding utf8

function Run($exe) { & "$kit\$exe" @args | Out-Host; if ($LASTEXITCODE) { throw "$exe failed" } }
# The list of images in different sizes.
Run makepri.exe createconfig /cf "$work\pri.xml" /dq en-US /o
Run makepri.exe new /pr $root /cf "$work\pri.xml" /of "$root\resources.pri" /mn "$root\AppxManifest.xml" /o
Run makeappx.exe pack /d $root /p $Out /o
Remove-Item -Recurse $work
