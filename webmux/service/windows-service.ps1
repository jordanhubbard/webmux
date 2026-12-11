[CmdletBinding()]
param(
  [Parameter(Position = 0)]
  [ValidateSet('install', 'uninstall', 'reconfigure', 'start', 'stop', 'restart', 'status')]
  [string]$Action = 'status',

  [string]$WebMuxHome,

  [switch]$LocalSystem
)

$ErrorActionPreference = 'Stop'
if (-not $WebMuxHome) {
  if ($env:WEBMUX_HOME) { $WebMuxHome = $env:WEBMUX_HOME }
  else { $WebMuxHome = Join-Path $env:USERPROFILE '.config\webmux' }
}
$ServiceName = 'WebMux'
$WinSWVersion = '2.14.2'
$WinSWHash = '362B15AF2F8914E56F79B47F464B3ED3B51E11C7ABA13A3D33CB536E7E0CDB69'
$WinSWUrl = "https://github.com/winsw/winsw/releases/download/v$WinSWVersion/WinSW.NET462.exe"
$ServiceDirectory = Join-Path $env:ProgramData 'WebMux'
$WrapperPath = Join-Path $ServiceDirectory 'WebMux.exe'
$ConfigPath = Join-Path $ServiceDirectory 'WebMux.xml'
$ApplicationDirectory = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
Import-Module (Join-Path $PSScriptRoot 'runtime.psm1') -Force

function Assert-WindowsAdministrator {
  if ($env:OS -ne 'Windows_NT') {
    throw 'Windows service management must be run on Windows.'
  }
  $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
  $principal = New-Object Security.Principal.WindowsPrincipal($identity)
  if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    throw 'Run this command from an elevated PowerShell window (Run as administrator).'
  }
}

function Escape-Xml([string]$Value) {
  return [Security.SecurityElement]::Escape($Value)
}

function Get-WebMuxService {
  return Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
}

function Write-ServiceConfig([string]$ServiceAccountXml = '') {
  $runtime = Get-WebMuxServiceRuntime -ApplicationDirectory $ApplicationDirectory
  $logDirectory = Join-Path $WebMuxHome 'logs'

  # WinSW expands this when it starts under the SCM-selected account. Keep
  # USERPROFILE and PATH from that account rather than the installing shell.
  $xml = @"
<service>
  <id>$ServiceName</id>
  <name>WebMux</name>
  <description>Web-native persistent SSH terminal multiplexer</description>
  <executable>$(Escape-Xml $runtime.Executable)</executable>
  <arguments>$(Escape-Xml $runtime.Arguments)</arguments>
  <workingdirectory>$(Escape-Xml $ApplicationDirectory)</workingdirectory>
  <env name="WEBMUX_ROOT" value="$(Escape-Xml $ApplicationDirectory)" />
  <env name="WEBMUX_HOME" value="$(Escape-Xml $WebMuxHome)" />
  <env name="HOME" value="%USERPROFILE%" />
  <startmode>Automatic</startmode>
  <delayedAutoStart />
  <stoptimeout>30 sec</stoptimeout>
  <stopparentprocessfirst>true</stopparentprocessfirst>
  <onfailure action="restart" delay="10 sec" />
  <resetfailure>1 hour</resetfailure>
  <logpath>$(Escape-Xml $logDirectory)</logpath>
  <log mode="roll" />
$ServiceAccountXml</service>
"@
  Set-Content -LiteralPath $ConfigPath -Value $xml -Encoding UTF8
}

function Save-VerifiedWinSW([string]$Destination) {
  $downloadPath = "$Destination.download"
  $downloadClock = [Diagnostics.Stopwatch]::StartNew()
  $downloadUri = [Uri]$WinSWUrl
  try {
    Add-Type -AssemblyName System.Net.Http
    Write-Host "Downloading WinSW $WinSWVersion..."
    for ($attempt = 1; $attempt -le 2; $attempt++) {
      $remaining = [Math]::Min(30, 60 - $downloadClock.Elapsed.TotalSeconds)
      if ($remaining -le 0) { throw 'WinSW download time budget exhausted.' }
      $handler = [Net.Http.HttpClientHandler]::new()
      $handler.AllowAutoRedirect = $false
      $client = [Net.Http.HttpClient]::new($handler)
      $client.Timeout = [TimeSpan]::FromSeconds($remaining)
      $client.MaxResponseContentBufferSize = 4MB
      $client.DefaultRequestHeaders.CacheControl = [Net.Http.Headers.CacheControlHeaderValue]::new()
      $client.DefaultRequestHeaders.CacheControl.NoCache = $true
      $client.DefaultRequestHeaders.Pragma.ParseAdd('no-cache')
      $client.DefaultRequestHeaders.UserAgent.ParseAdd("WebMux-WinSW/$WinSWVersion")
      $requestDeadline = [Threading.CancellationTokenSource]::new()
      $requestDeadline.CancelAfter([TimeSpan]::FromSeconds($remaining))
      $response = $null
      try {
        # ResponseContentRead and one shared token bound all redirects and
        # the whole body. No certificate, proxy authentication or hash bypass.
        $nextUri = $downloadUri
        for ($redirect = 0; $redirect -le 5; $redirect++) {
          try {
            $response = $client.GetAsync($nextUri, $requestDeadline.Token).GetAwaiter().GetResult()
          } catch {
            # Exception messages can contain a signed redirect URL. Retain only
            # the exception type; never print the raw URL, headers or body.
            $failureType = $_.Exception.GetBaseException().GetType().Name
            Write-Host ("WinSW download transport failure: " + $failureType)
            throw 'WinSW download failed before a complete response (transport or timeout).'
          }
          if ([int]$response.StatusCode -notin @(301, 302, 303, 307, 308)) { break }
          if ($redirect -eq 5 -or $null -eq $response.Headers.Location) {
            throw 'WinSW download redirect limit or location is invalid.'
          }
          try { $nextUri = [Uri]::new($nextUri, $response.Headers.Location) }
          catch { throw 'WinSW download redirect location is invalid.' }
          $originalAuthority = $nextUri.DnsSafeHost -eq $downloadUri.DnsSafeHost -and $nextUri.Port -eq $downloadUri.Port
          $officialAsset = $nextUri.DnsSafeHost -eq 'release-assets.githubusercontent.com' -and $nextUri.IsDefaultPort
          if ($nextUri.Scheme -ne $downloadUri.Scheme -or $nextUri.UserInfo -or (-not $originalAuthority -and -not $officialAsset)) {
            throw 'WinSW download redirect authority is not allowed.'
          }
          $response.Dispose()
          $response = $null
        }
        $status = [int]$response.StatusCode
        $diagnostic = [ordered]@{
          component = 'WinSW'; attempt = $attempt; status = $status
          downloadHost = $response.RequestMessage.RequestUri.DnsSafeHost
          elapsedMs = $downloadClock.ElapsedMilliseconds
        }
        if ($response.Headers.Date) {
          $diagnostic.serverDateUTC = $response.Headers.Date.ToUniversalTime().ToString('o')
        }
        # Public release-asset authorization may expire before delivery. These
        # numeric claims help diagnose that boundary without retaining tokens.
        $finalQuery = $response.RequestMessage.RequestUri.Query
        if ($finalQuery -match '(?:[?&])jwt=([^&]{1,8192})(?:&|$)') {
          try {
            $parts = [Uri]::UnescapeDataString($Matches[1]).Split('.')
            if ($parts.Length -eq 3) {
              $encoded = $parts[1].Replace('-', '+').Replace('_', '/')
              $encoded += '=' * ((4 - $encoded.Length % 4) % 4)
              $claims = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($encoded)) | ConvertFrom-Json
              foreach ($claimName in @('nbf', 'exp')) {
                $seconds = [long]0
                if ([long]::TryParse([string]$claims.$claimName, [ref]$seconds)) {
                  $diagnostic["jwt_$claimName"] = $seconds
                }
              }
            }
          } catch { <# Optional untrusted metadata must not alter admission. #> }
        }
        Write-Host ('WinSW download response: ' + ($diagnostic | ConvertTo-Json -Compress))
        if ($attempt -eq 1 -and $status -in @(502, 503, 504, 618)) {
          # After a gateway failure or expired authorization, retry from the
          # pinned release URL and obtain a new signed asset redirect.
          $fresh = [UriBuilder]::new($WinSWUrl)
          $query = $fresh.Query.TrimStart('?')
          if ($query) { $query += '&' }
          $fresh.Query = $query + 'webmux_download=' + [Guid]::NewGuid().ToString('N')
          $downloadUri = $fresh.Uri
          continue
        }
        if (-not $response.IsSuccessStatusCode) {
          throw "WinSW download failed (HTTP $status); no wrapper was installed."
        }
        [IO.File]::WriteAllBytes($downloadPath, $response.Content.ReadAsByteArrayAsync().GetAwaiter().GetResult())
        $actualHash = (Get-FileHash -LiteralPath $downloadPath -Algorithm SHA256).Hash
        if ($actualHash -ne $WinSWHash) {
          throw "WinSW checksum verification failed: expected $WinSWHash, received $actualHash"
        }
        Move-Item -LiteralPath $downloadPath -Destination $Destination
        return
      } finally {
        if ($null -ne $response) { $response.Dispose() }
        $requestDeadline.Dispose()
        $client.Dispose()
      }
    }
  } finally {
    if (Test-Path -LiteralPath $downloadPath) {
      Remove-Item -LiteralPath $downloadPath -Force
    }
  }
}

function Install-WinSW {
  if (Test-Path -LiteralPath $WrapperPath) {
    $actualHash = (Get-FileHash -LiteralPath $WrapperPath -Algorithm SHA256).Hash
    if ($actualHash -eq $WinSWHash) { return }
    throw "Unexpected checksum for $WrapperPath. Remove it before retrying the install."
  }
  Save-VerifiedWinSW $WrapperPath
}

function Install-WebMuxService {
  if (Get-WebMuxService) {
    throw "The $ServiceName service is already installed. Run the uninstall command first."
  }
  $null = Get-WebMuxServiceRuntime -ApplicationDirectory $ApplicationDirectory
  if (-not (Get-Command ssh.exe -CommandType Application -ErrorAction SilentlyContinue)) {
    throw 'OpenSSH Client is required: ssh.exe was not found on PATH.'
  }

  New-Item -ItemType Directory -Path $ServiceDirectory -Force | Out-Null
  New-Item -ItemType Directory -Path (Join-Path $WebMuxHome 'logs') -Force | Out-Null
  Install-WinSW

  $accountXml = ''
  $plainPassword = $null
  if ($LocalSystem) {
    $accountXml = "  <serviceaccount>`r`n    <user>LocalSystem</user>`r`n  </serviceaccount>`r`n"
    Write-Warning 'Installing as LocalSystem. User SSH keys and known-hosts files will not be available.'
  } else {
    $currentAccount = [Security.Principal.WindowsIdentity]::GetCurrent().Name
    $credential = Get-Credential -UserName $currentAccount -Message 'Enter the password for the Windows account that will run WebMux'
    if (-not $credential) { throw 'Service account credentials are required.' }
    $accountParts = $credential.UserName.Split('\', 2)
    if ($accountParts.Count -ne 2) {
      throw 'The service account must be in DOMAIN\user or COMPUTER\user form.'
    }
    $plainPassword = $credential.GetNetworkCredential().Password
    $accountXml = "  <serviceaccount>`r`n    <domain>$(Escape-Xml $accountParts[0])</domain>`r`n    <user>$(Escape-Xml $accountParts[1])</user>`r`n    <password>$(Escape-Xml $plainPassword)</password>`r`n    <allowservicelogon>true</allowservicelogon>`r`n  </serviceaccount>`r`n"
  }

  try {
    Write-ServiceConfig $accountXml
    & $WrapperPath install
    if ($LASTEXITCODE -ne 0) { throw "WinSW service installation failed with exit code $LASTEXITCODE." }
  } finally {
    # The password is only needed while registering the service. Never retain it
    # in the WinSW configuration that remains on disk.
    $plainPassword = $null
    Write-ServiceConfig
  }

  Start-Service -Name $ServiceName
  (Get-Service -Name $ServiceName).WaitForStatus('Running', [TimeSpan]::FromSeconds(30))
  Write-Host "WebMux service installed and running."
  Write-Host "Configuration: $WebMuxHome"
  Write-Host "Service logs: $(Join-Path $WebMuxHome 'logs')"
}

function Remove-WebMuxServiceFile([string]$Path) {
  $clock = [Diagnostics.Stopwatch]::StartNew()
  $waited = $false
  while ($true) {
    try {
      Remove-Item -LiteralPath $Path -Force -ErrorAction Stop
      if ($waited) {
        Write-Host "Removed $(Split-Path -Leaf $Path) after Windows released the file."
      }
      return
    } catch [System.Management.Automation.ItemNotFoundException] {
      return
    } catch {
      $cause = $_.Exception.GetBaseException()
      $code = $cause.HResult -band 0xffff
      # A stopped SCM entry does not prove the executable is available for deletion.
      if ($code -notin @(5, 32, 33) -or $clock.Elapsed.TotalSeconds -ge 5) { throw }
      $waited = $true
      Start-Sleep -Milliseconds 100
    }
  }
}

function Uninstall-WebMuxService {
  $service = Get-WebMuxService
  if (-not $service) {
    Write-Host 'WebMux service is not installed.'
    return
  }
  if ($service.Status -ne 'Stopped') {
    Stop-Service -Name $ServiceName
    $service.WaitForStatus('Stopped', [TimeSpan]::FromSeconds(30))
  }
  # WinSW opens its configured log before processing "uninstall". Those logs
  # belong to the service account, and an operator need not have data access.
  # Use the SCM control plane directly; preserve all private runtime state.
  $service.Dispose()
  & (Join-Path $env:SystemRoot 'System32/sc.exe') delete $ServiceName
  if ($LASTEXITCODE -ne 0) { throw "SCM service removal failed with exit code $LASTEXITCODE." }
  $deadline = [DateTime]::UtcNow.AddSeconds(30)
  do {
    $remaining = Get-WebMuxService
    if (-not $remaining) { break }
    $remaining.Dispose()
    if ([DateTime]::UtcNow -ge $deadline) { throw 'Service deletion remains pending; close other service controllers before retrying. Runtime and wrapper files were preserved.' }
    Start-Sleep -Milliseconds 100
  } while ($true)

  Remove-WebMuxServiceFile $WrapperPath
  Remove-WebMuxServiceFile $ConfigPath
  if ((Test-Path -LiteralPath $ServiceDirectory) -and
      -not (Get-ChildItem -LiteralPath $ServiceDirectory -Force | Select-Object -First 1)) {
    Remove-Item -LiteralPath $ServiceDirectory -Force
  }
  Write-Host 'WebMux service uninstalled. Runtime data and logs were preserved.'
}

function Reconfigure-WebMuxService {
  $service = Get-WebMuxService
  if (-not $service) { throw 'Install the WebMux service before reconfiguring it.' }
  $runtime = Get-WebMuxServiceRuntime -ApplicationDirectory $ApplicationDirectory
  $original = [IO.File]::ReadAllBytes($ConfigPath)
  $definition = New-Object System.Xml.XmlDocument
  $definition.XmlResolver = $null
  $definition.Load($ConfigPath)
  if ($definition.SelectSingleNode('/service/id').InnerText -ne $ServiceName) { throw 'Unexpected WinSW service identity.' }
  foreach ($name in @('executable', 'arguments', 'workingdirectory')) {
    if ($definition.SelectNodes("/service/$name").Count -ne 1) { throw "Expected one WinSW $name element." }
  }
  $roots = $definition.SelectNodes('/service/env[@name="WEBMUX_ROOT"]')
  if ($roots.Count -ne 1) { throw 'Expected one WEBMUX_ROOT environment entry.' }
  $definition.SelectSingleNode('/service/executable').InnerText = $runtime.Executable
  $definition.SelectSingleNode('/service/arguments').InnerText = $runtime.Arguments
  $definition.SelectSingleNode('/service/workingdirectory').InnerText = $ApplicationDirectory
  $roots[0].SetAttribute('value', $ApplicationDirectory)
  $wasRunning = $service.Status -eq 'Running'
  if ($service.Status -ne 'Stopped' -and -not $wasRunning) { throw "Wait for the service's pending transition before reconfiguring: $($service.Status)" }
  $installedWrapperHash = (Get-FileHash -LiteralPath $WrapperPath -Algorithm SHA256).Hash
  $upgradeWrapper = $installedWrapperHash -ne $WinSWHash
  if ($upgradeWrapper) {
    # Only the previously shipped, verified wrapper may migrate. Unknown bytes
    # require owner inspection; do not replace an arbitrary service executable.
    if ($installedWrapperHash -ne 'B5066B7BBDFBA1293E5D15CDA3CAAEA88FBEAB35BD5B38C41C913D492AADFC4F') {
      throw 'Unrecognized installed WinSW wrapper; reconfigure did not change the service.'
    }
    if ($service.Status -ne 'Stopped') {
      throw 'Stop the legacy WinSW service before reconfiguring its wrapper. No configuration or executable was changed.'
    }
  }
  $temporary = Join-Path $ServiceDirectory "WebMux-$([Guid]::NewGuid()).xml.tmp"
  $wrapperStage = Join-Path $ServiceDirectory "WebMux-$([Guid]::NewGuid()).exe.tmp"
  $wrapperBackup = Join-Path $ServiceDirectory "WebMux-$([Guid]::NewGuid()).exe.rollback"
  $replaced = $false
  $wrapperReplaced = $false
  $completed = $false
  try {
    # Serialize and validate the new runtime before stopping the current service.
    $definition.Save($temporary)
    if ($upgradeWrapper) { Save-VerifiedWinSW $wrapperStage }
    if ($wasRunning) {
      Stop-Service -Name $ServiceName
      $service.WaitForStatus('Stopped', [TimeSpan]::FromSeconds(30))
    }
    if ($upgradeWrapper) {
      if ((Get-WebMuxService).Status -ne 'Stopped' -or
          (Get-FileHash -LiteralPath $WrapperPath -Algorithm SHA256).Hash -ne $installedWrapperHash) {
        throw 'The stopped legacy wrapper changed during preparation; reconfigure did not replace it.'
      }
      [IO.File]::Replace($wrapperStage, $WrapperPath, $wrapperBackup)
      $wrapperReplaced = $true
    }
    # PowerShell coerces $null to an empty string for this .NET string parameter.
    [IO.File]::Replace($temporary, $ConfigPath, [System.Management.Automation.Language.NullString]::Value)
    $replaced = $true
    if ($wasRunning) {
      Start-Service -Name $ServiceName
      (Get-Service -Name $ServiceName).WaitForStatus('Running', [TimeSpan]::FromSeconds(30))
    }
    $completed = $true
  } catch {
    $failure = $_
    if ($replaced -or $wrapperReplaced) {
      $current = Get-WebMuxService
      if ($current.Status -ne 'Stopped') {
        Stop-Service -Name $ServiceName
        $current.WaitForStatus('Stopped', [TimeSpan]::FromSeconds(30))
      }
      if ($replaced) {
        [IO.File]::WriteAllBytes($temporary, $original)
        [IO.File]::Replace($temporary, $ConfigPath, [System.Management.Automation.Language.NullString]::Value)
      }
      if ($wrapperReplaced) {
        [IO.File]::Replace($wrapperBackup, $WrapperPath, [System.Management.Automation.Language.NullString]::Value)
        $wrapperReplaced = $false
      }
    }
    if ($wasRunning -and (Get-WebMuxService).Status -eq 'Stopped') {
      Start-Service -Name $ServiceName
      (Get-Service -Name $ServiceName).WaitForStatus('Running', [TimeSpan]::FromSeconds(30))
    }
    throw $failure
  } finally {
    if (Test-Path -LiteralPath $temporary) { Remove-Item -LiteralPath $temporary -Force }
    if (Test-Path -LiteralPath $wrapperStage) { Remove-Item -LiteralPath $wrapperStage -Force }
    # A failed rollback retains its only original executable for recovery.
    if ($completed -and (Test-Path -LiteralPath $wrapperBackup)) { Remove-Item -LiteralPath $wrapperBackup -Force }
  }
  Write-Host "WebMux service runtime reconfigured to $($runtime.Backend). Existing account and environment were preserved."
}

Assert-WindowsAdministrator

switch ($Action) {
  'install' { Install-WebMuxService }
  'uninstall' { Uninstall-WebMuxService }
  'reconfigure' {
    if ($PSBoundParameters.ContainsKey('WebMuxHome') -or $LocalSystem) {
      throw 'Reconfigure preserves the installed home and service account; omit WebMuxHome and LocalSystem.'
    }
    Reconfigure-WebMuxService
  }
  'start' {
    Start-Service -Name $ServiceName
    (Get-Service -Name $ServiceName).WaitForStatus('Running', [TimeSpan]::FromSeconds(30))
    Write-Host 'WebMux service is running.'
  }
  'stop' {
    Stop-Service -Name $ServiceName
    (Get-Service -Name $ServiceName).WaitForStatus('Stopped', [TimeSpan]::FromSeconds(30))
    Write-Host 'WebMux service is stopped.'
  }
  'restart' {
    Restart-Service -Name $ServiceName
    (Get-Service -Name $ServiceName).WaitForStatus('Running', [TimeSpan]::FromSeconds(30))
    Write-Host 'WebMux service is running.'
  }
  'status' {
    $service = Get-WebMuxService
    if ($service) { $service | Format-Table -AutoSize Name, Status, StartType }
    else { Write-Host 'WebMux service is not installed.' }
  }
}
