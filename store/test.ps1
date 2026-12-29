# Installs the package like the Store does, and checks what is different there.
# For the build on GitHub: it trusts a certificate and removes Lanhalla again.
param(
  [Parameter(Mandatory)] [string] $Package,  # the .msix
  [Parameter(Mandatory)] [string] $Zip       # the folder with the version from the zip
)
$ErrorActionPreference = 'Stop'
if (-not $env:CI) { throw 'Only for the build: this erases the data of Lanhalla on this PC.' }
$web = 'http://localhost:8420'
$old = "$env:LOCALAPPDATA\Lanhalla"
$id = Get-Content "$PSScriptRoot\identity.json" -Raw | ConvertFrom-Json

function Check($ok, $what) { if (-not $ok) { throw "NOT OK: $what" }; Write-Host "ok: $what" }
function WaitFor($what, $test) {
  foreach ($i in 1..60) { try { if (& $test) { Write-Host "ok: $what"; return } } catch {}; Start-Sleep -Milliseconds 500 }
  throw "NOT OK: $what"
}
function Admin($method, $path, $body) {
  $a = @{ Method = $method; Uri = "$web$path"; WebSession = $script:admin; ContentType = 'application/json' }
  if ($null -ne $body) { $a.Body = ConvertTo-Json $body -Compress }
  Invoke-RestMethod @a
}
function Status { Invoke-RestMethod "$web/api/admin/status" }
$admin = [Microsoft.PowerShell.Commands.WebRequestSession]::new()
Add-Type -Namespace Win -Name Pkg -MemberDefinition @'
[DllImport("kernel32.dll", CharSet = CharSet.Unicode)] public static extern int GetPackageFamilyName(IntPtr process, ref int size, System.Text.StringBuilder name);
'@
function FamilyOf($process) {
  $size = 256; $name = [Text.StringBuilder]::new(256)
  if ([Win.Pkg]::GetPackageFamilyName($process.Handle, [ref] $size, $name) -eq 0) { $name.ToString() } else { '' }
}

# Someone who used the version from the zip before.
$p = Start-Process "$Zip\lanhalla.exe" -ArgumentList '-no-browser' -PassThru
WaitFor 'the version from the zip starts' { (Status).passwordSet -eq $false }
Admin POST '/api/admin/password' @{ password = 'only for this test' } | Out-Null
Admin PUT '/api/admin/org' @{ name = 'From the zip'; lang = 'nl'; brand = '#112233'; accent = '#FFD23F'; plate = 'none' } | Out-Null
Admin POST '/api/admin/quit' @{} | Out-Null
$p.WaitForExit()
$before = Get-ChildItem $old -Recurse -File | ForEach-Object { "$($_.FullName) $((Get-FileHash $_.FullName).Hash)" }

# Install.
$kit = (Get-ChildItem 'C:\Program Files (x86)\Windows Kits\10\bin\10.*\x64\signtool.exe' | Select-Object -Last 1).FullName
$cert = New-SelfSignedCertificate -Type Custom -Subject $id.publisher -KeyUsage DigitalSignature -CertStoreLocation Cert:\CurrentUser\My -FriendlyName 'Lanhalla test' `
  -TextExtension '2.5.29.37={text}1.3.6.1.5.5.7.3.3', '2.5.29.19={text}'
Export-Certificate -Cert $cert -FilePath "$env:RUNNER_TEMP\test.cer" | Out-Null
Import-Certificate -FilePath "$env:RUNNER_TEMP\test.cer" -CertStoreLocation Cert:\LocalMachine\TrustedPeople | Out-Null
$signed = "$env:RUNNER_TEMP\signed.msix"
Copy-Item $Package $signed
& $kit sign /fd SHA256 /sha1 $cert.Thumbprint $signed | Out-Host
if ($LASTEXITCODE) { throw 'signing failed' }
Add-AppxPackage $signed
$app = Get-AppxPackage $id.name
Check $app 'Windows installs the package'
$family = $app.PackageFamilyName
$data = "$env:LOCALAPPDATA\Packages\$family\LocalState\Lanhalla"

# Partner Center refuses a package with an application that is not in the Start menu.
$apps = @((Get-AppxPackageManifest $app).Package.Applications.Application)
Check ($apps.Count -eq 1 -and $apps[0].VisualElements.AppListEntry -ne 'none') 'every application is in the Start menu'

$rules = Get-NetFirewallApplicationFilter -PolicyStore ActiveStore | Where-Object Program -like "*$($app.PackageFullName)*" | Get-NetFirewallRule | ForEach-Object {
  $port = $_ | Get-NetFirewallPortFilter
  "$($_.Direction) $($_.Action) $($_.Profile) $($port.Protocol) $($port.LocalPort)"
}
$rules | Out-Host
Check (@($rules) -contains 'Inbound Allow Private TCP 8420' -and @($rules) -contains 'Inbound Allow Private UDP 8432' -and @($rules).Count -eq 2) 'the firewall lets phones in, only on private networks'

# The first start, from the Start menu.
Start-Process "shell:AppsFolder\$family!Lanhalla"
WaitFor 'it starts from the Start menu, with the data of the zip' { (Status).passwordSet }
$server = Get-Process lanhalla; Write-Host "$(FamilyOf $server) $($server.Path)"
Check ((FamilyOf $server) -eq $family) 'it runs as the Store version'
Check (Test-Path "$data\lanhalla.db") 'the data is in the folder of the Store version'
Check ((Invoke-RestMethod "$web/api/public").org.name -eq 'From the zip') 'the name of the organisation came along'
Check (@(powercfg -requests | Select-String 'lanhalla\.exe').Count -eq 2) 'the PC stays awake'
WaitFor 'it opens the browser' { Get-Process msedge }
Get-Process msedge | ForEach-Object { if (FamilyOf $_) { throw 'NOT OK: the browser runs inside the package' } }
Get-Process msedge | Stop-Process -Force -ErrorAction SilentlyContinue

Admin POST '/api/admin/login' @{ password = 'only for this test' } | Out-Null
Admin PUT '/api/admin/edition' @{ name = 'Test'; from = '2030-01-01'; to = '2030-01-02'; place = '' } | Out-Null
Admin POST '/api/admin/setup-done' @{} | Out-Null
Admin PUT '/api/admin/cast' @{ on = $true } | Out-Null
WaitFor 'MediaMTX runs from the package' { (Admin GET '/api/admin/state').cast.running }

# A temporary address for players at home. Cloudflare may refuse one, so only
# starting the program from the package counts.
Admin PUT '/api/admin/outside/quick' @{ on = $true } | Out-Null
WaitFor 'cloudflared runs from the package' { (FamilyOf (Get-Process cloudflared)) -eq $family }
Admin PUT '/api/admin/outside/quick' @{ on = $false } | Out-Null
Check (-not (Get-Process cloudflared -ErrorAction SilentlyContinue)) 'it stops again'

# A player opens the link on the page.
$code = (Admin POST '/api/admin/players' @{ name = 'Test' }).code
$player = [Microsoft.PowerShell.Commands.WebRequestSession]::new()
Invoke-RestMethod "http://127.0.0.1:8420/api/login" -Method Post -WebSession $player -ContentType 'application/json' -Body (@{ code = $code } | ConvertTo-Json) | Out-Null
$cast = Invoke-RestMethod 'http://127.0.0.1:8420/api/cast' -WebSession $player
Check ($cast.store -eq "https://apps.microsoft.com/detail/$($id.storeID)") 'players see the button for the Store'
$link = $cast.link
Start-Process $link
WaitFor 'the link opens the program for players' { Get-Process spelbeeld }
Check ((FamilyOf (Get-Process spelbeeld)) -eq $family) 'it comes from the package'
Check (@(Get-Process lanhalla).Count -eq 1) 'the link does not start Lanhalla again'
WaitFor 'it opens its page' { Get-Process msedge }
Start-Sleep 3
Check (Get-Process spelbeeld) 'it keeps running while its page is open'
Get-Process msedge | ForEach-Object { if (FamilyOf $_) { throw 'NOT OK: the browser runs inside the package' } }
Write-Host 'ok: the browser runs outside the package'
Get-Process msedge | Stop-Process -Force -ErrorAction SilentlyContinue
WaitFor 'it stops when its page is closed' { -not (Get-Process spelbeeld -ErrorAction SilentlyContinue) }

Admin POST '/api/admin/quit' @{} | Out-Null
WaitFor 'Lanhalla stops' { -not (Get-Process lanhalla, mediamtx, cloudflared -ErrorAction SilentlyContinue) }

# A forgotten password: what the guide says to type.
Start-Process "$env:LOCALAPPDATA\Microsoft\WindowsApps\lanhalla.exe" -ArgumentList '-reset-password', '-no-browser'
WaitFor 'lanhalla -reset-password works' { (Status).passwordSet -eq $false }
Admin POST '/api/admin/password' @{ password = 'only for this test' } | Out-Null
Admin POST '/api/admin/quit' @{} | Out-Null
WaitFor 'Lanhalla stops again' { -not (Get-Process lanhalla -ErrorAction SilentlyContinue) }

# Starting all over. The data of the zip must not come back, also not at the next start.
Start-Process "shell:AppsFolder\$family!Lanhalla"
WaitFor 'it starts once more' { (Status).passwordSet }
Admin POST '/api/admin/login' @{ password = 'only for this test' } | Out-Null
Admin DELETE '/api/admin/everything' @{ name = 'From the zip' } | Out-Null
WaitFor 'it starts all over by itself' { (Status).passwordSet -eq $false }
Check ((Invoke-RestMethod "$web/api/public").org.name -eq '') 'the organisation is gone'
Check (-not (Test-Path "$data\cast.json")) 'the settings of the game view are gone'
Admin POST '/api/admin/password' @{ password = 'only for this test' } | Out-Null
Admin POST '/api/admin/quit' @{} | Out-Null
WaitFor 'Lanhalla stops for the third time' { -not (Get-Process lanhalla -ErrorAction SilentlyContinue) }
Start-Process "shell:AppsFolder\$family!Lanhalla"
WaitFor 'it starts with the new password' { (Status).passwordSet }
Check ((Invoke-RestMethod "$web/api/public").org.name -eq '') 'the data of the zip did not come back'
Admin POST '/api/admin/login' @{ password = 'only for this test' } | Out-Null
Admin POST '/api/admin/quit' @{} | Out-Null
WaitFor 'Lanhalla stops for the last time' { -not (Get-Process lanhalla -ErrorAction SilentlyContinue) }

$after = Get-ChildItem $old -Recurse -File | ForEach-Object { "$($_.FullName) $((Get-FileHash $_.FullName).Hash)" }
Check (-not (Compare-Object $before $after)) 'the data of the version from the zip did not change'

$app | Remove-AppxPackage
Check (-not (Test-Path $data)) 'removing the app removes its data'
Check (Test-Path "$old\lanhalla.db") 'the data of the version from the zip is still there'
