# Run only on an isolated Windows runner: exercise the actual WinSW lifecycle.
[CmdletBinding()]
param([Parameter(Mandatory = $true)][string]$BundleDirectory, [switch]$UserAccount,
      [string]$DiagnosticsDirectory)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'qualification-process.ps1')
. (Join-Path $PSScriptRoot 'service-fixture-identity.ps1')
$fixtureIdentity = $null
$primaryFailure = $null
if (-not $DiagnosticsDirectory) {
  $DiagnosticsDirectory = Join-Path ([IO.Path]::GetTempPath()) "webmux-service-diagnostics-$([Guid]::NewGuid())"
}
$serviceEvidence = Join-Path $DiagnosticsDirectory "service-$([Guid]::NewGuid())"
[IO.Directory]::CreateDirectory($serviceEvidence) | Out-Null
Write-QualificationPhase $serviceEvidence 'service-smoke' 'starting'
function Save-ServiceDiagnostics {
  # No XML, auth configuration, environment, account passwords or session logs.
  try {
    Get-CimInstance Win32_Service -Filter "Name='WebMux'" |
      Select-Object Name, State, ExitCode, ServiceSpecificExitCode |
      ConvertTo-Json | Set-Content -LiteralPath (Join-Path $serviceEvidence 'service-status.json')
    if ($fixtureIdentity) {
      foreach ($entry in $fixtureIdentity.Logs().GetEnumerator()) {
        [IO.File]::WriteAllText((Join-Path $serviceEvidence ('server-' + $entry.Key)), $entry.Value)
      }
    } else {
      [IO.File]::WriteAllText((Join-Path $serviceEvidence 'private-log-access.json'), '{"state":"unavailable","reason":"service identity was not captured"}')
    }
  } catch {
    $errorType = $_.Exception.GetBaseException().GetType().Name
    Write-Warning "Could not collect all service fixture diagnostics ($errorType)."
    try {
      @{ state = 'unavailable'; error_type = $errorType } |
        ConvertTo-Json | Set-Content -LiteralPath (Join-Path $serviceEvidence 'private-log-access.json')
    } catch { Write-Warning 'Could not retain private-log access status.' }
  }
}

$serviceDirectory = Join-Path $env:ProgramData 'WebMux'
if ((Get-Service -Name WebMux -ErrorAction SilentlyContinue) -or (Test-Path -LiteralPath $serviceDirectory)) {
  throw 'Service smoke requires an isolated machine without an existing WebMux service or wrapper directory.'
}
$root = (Resolve-Path -LiteralPath $BundleDirectory).Path
$installer = Join-Path $root 'service/windows-service.ps1'
# A different service account cannot inspect the runner administrator's private
# AppData ancestors when Go resolves configuration paths. Keep fixture data out
# of that profile; grant access only to this disposable directory below.
$homeDirectory = Join-Path $env:ProgramData "webmux-service-smoke-$([Guid]::NewGuid())"
$listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
$listener.Start()
$port = $listener.LocalEndpoint.Port
$listener.Stop()
[IO.Directory]::CreateDirectory((Join-Path $homeDirectory 'config')) | Out-Null
$appFile = Join-Path $homeDirectory 'config/app.yaml'
$app = [IO.File]::ReadAllText((Join-Path $PSScriptRoot '../webmux/config.defaults/app.yaml'))
$app = $app.Replace('name: webmux', 'name: native-service-smoke').Replace('listen_host: 0.0.0.0', 'listen_host: 127.0.0.1')
$app = $app -replace '(?m)^(\s*http_port:)\s*\d+', "`$1 $port"
$app = $app -replace '(?m)^(\s*https_port:)\s*\d+', '${1} 0'
$app = $app -replace '(?m)^(\s*session_logging:\r?\n\s*enabled:)\s*false', '${1} true'
[IO.File]::WriteAllText($appFile, $app)
[IO.File]::WriteAllText((Join-Path $homeDirectory 'config/auth.yaml'), "auth:`n  mode: none`n  users: []`n")
$url = "http://127.0.0.1:$port"
$fixtureAccount = $null
$fixtureSid = $null
$fixtureCredential = $null
$installerProfile = Join-Path $serviceEvidence "webmux-installer-only-$([Guid]::NewGuid())"
function Install-FixtureService([switch]$SystemAccount) {
  $previousProfile = $env:USERPROFILE
  try {
    # The service must use its SCM account, not an arbitrary installing shell.
    $env:USERPROFILE = $installerProfile
    if ($SystemAccount) { & $installer install -LocalSystem -WebMuxHome $homeDirectory }
    else { & $installer install -WebMuxHome $homeDirectory }
  } finally { $env:USERPROFILE = $previousProfile }
}
function Grant-FixtureAccess([string]$Directory, [string]$Rights) {
  & icacls.exe $Directory /grant:r "*${fixtureSid}:(OI)(CI)$Rights" /T /Q | Out-Null
  if ($LASTEXITCODE -ne 0) { throw "Could not grant fixture account access to $Directory" }
}
function Set-FixtureDataOwner([string]$Sid) {
  [IO.Directory]::CreateDirectory((Join-Path $homeDirectory 'logs')) | Out-Null
  & icacls.exe $homeDirectory /grant:r "*${Sid}:(OI)(CI)F" /T /Q | Out-Null
  if ($LASTEXITCODE -ne 0) { throw 'Could not grant the service identity its disposable fixture data.' }
  & icacls.exe $homeDirectory /setowner "*$Sid" /T /Q | Out-Null
  if ($LASTEXITCODE -ne 0) { throw 'Could not establish service ownership of disposable fixture data.' }
}
function Wait-Healthy {
  $deadline = [DateTime]::UtcNow.AddSeconds(30)
  do {
    try {
      $health = Invoke-RestMethod -Uri "$url/api/health" -TimeoutSec 2
      if ($health.status -eq 'ok' -and $health.name -eq 'native-service-smoke') { return }
    } catch { }
    Start-Sleep -Milliseconds 200
  } while ([DateTime]::UtcNow -lt $deadline)
  throw 'Native Windows service did not become healthy.'
}
function Test-ReconfigureRollback {
  $rollbackPath = Join-Path $serviceDirectory 'WebMux.xml'
  $before = [Convert]::ToBase64String([IO.File]::ReadAllBytes($rollbackPath))
  $attempt = [PSCustomObject]@{ Count = 0 }
  # Scope the injected failure to this invocation. Stop, XML replacement and
  # rollback remain real; the second start delegates to the Windows cmdlet.
  function Start-Service {
    param([string]$Name)
    if ($Name -ne 'WebMux') { throw 'Rollback fixture targeted an unexpected service.' }
    $attempt.Count++
    $current = [Convert]::ToBase64String([IO.File]::ReadAllBytes($rollbackPath))
    if ($attempt.Count -eq 1) {
      if ((Get-Service -Name $Name).Status -ne 'Stopped') { throw 'Reconfigure did not stop before replacing its definition.' }
      if ($current -ceq $before) { throw 'Failure injection did not reach the replaced definition.' }
      throw 'Injected fixture startup failure after XML replacement'
    }
    if ($attempt.Count -ne 2 -or $current -cne $before) { throw 'Rollback did not restore the original definition before restart.' }
    Microsoft.PowerShell.Management\Start-Service -Name $Name
  }
  $rejected = $false
  try { & $installer reconfigure } catch {
    if ($_.Exception.Message -ne 'Injected fixture startup failure after XML replacement') { throw }
    $rejected = $true
  }
  if (-not $rejected -or $attempt.Count -ne 2) { throw 'Reconfigure did not report the failure and attempt recovery.' }
  if ([Convert]::ToBase64String([IO.File]::ReadAllBytes($rollbackPath)) -cne $before) { throw 'Rollback changed original XML bytes.' }
  if ((Get-Service -Name WebMux).Status -ne 'Running') { throw 'Rollback did not restore the running service.' }
  if ((Get-CimInstance Win32_Service -Filter "Name='WebMux'").StartName -ne $account) { throw 'Rollback changed the service account.' }
  Wait-Healthy
  if (@(Get-ChildItem -LiteralPath $serviceDirectory -Filter 'WebMux-*.xml.tmp').Count -ne 0) { throw 'Rollback retained temporary definitions.' }
  Write-Host 'Reconfigure restored original XML bytes, account and running service after injected startup failure.'
}
function Test-RunningLegacyWrapperRefusal {
  $beforeService = Get-CimInstance Win32_Service -Filter "Name='WebMux'"
  $beforeDefinition = [IO.File]::ReadAllBytes((Join-Path $serviceDirectory 'WebMux.xml'))
  # Inject only the observed legacy hash. The installed wrapper, native process,
  # SCM account and configuration stay real, so premature Stop is observable.
  function Get-FileHash {
    param([string]$LiteralPath, [string]$Algorithm)
    if ($LiteralPath -ne (Join-Path $serviceDirectory 'WebMux.exe') -or $Algorithm -ne 'SHA256') {
      throw 'Legacy-hash control observed an unexpected file operation.'
    }
    return [PSCustomObject]@{ Hash = 'B5066B7BBDFBA1293E5D15CDA3CAAEA88FBEAB35BD5B38C41C913D492AADFC4F' }
  }
  $rejected = $false
  try { & $installer reconfigure } catch {
    if ($_.Exception.Message -notmatch '^Stop the legacy WinSW service before reconfiguring its wrapper\.') { throw }
    $rejected = $true
  }
  if (-not $rejected) { throw 'Reconfigure replaced a running legacy wrapper.' }
  $afterService = Get-CimInstance Win32_Service -Filter "Name='WebMux'"
  if ($afterService.State -ne 'Running' -or $afterService.ProcessId -ne $beforeService.ProcessId -or $afterService.StartName -ne $beforeService.StartName) {
    throw 'Running legacy-wrapper refusal changed the native service or account.'
  }
  if ([Convert]::ToBase64String([IO.File]::ReadAllBytes((Join-Path $serviceDirectory 'WebMux.xml'))) -cne [Convert]::ToBase64String($beforeDefinition)) {
    throw 'Running legacy-wrapper refusal changed the definition.'
  }
  Wait-Healthy
  Write-Host 'Injected legacy-hash refusal preserved the real running service PID, account and definition.'
}

function Save-LegacyWinSWFixture([string]$InstallerScript, [string]$Destination) {
  # Invoke the installed downloader without running the installer's SCM/action
  # dispatch. Keep the original legacy bytes and the shipped HTTP/hash bounds.
  $tokens = $null; $parseErrors = $null
  $ast = [Management.Automation.Language.Parser]::ParseFile((Resolve-Path -LiteralPath $InstallerScript).Path, [ref]$tokens, [ref]$parseErrors)
  if ($parseErrors.Count -ne 0) { throw 'Legacy fixture installer has parse errors.' }
  $functions = @($ast.FindAll({ param($node)
    $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Save-VerifiedWinSW'
  }, $true))
  if ($functions.Count -ne 1) { throw 'Legacy fixture requires exactly one shipped WinSW downloader.' }
  . ([scriptblock]::Create($functions[0].Extent.Text))
  $WinSWVersion = '2.12.0'
  $WinSWHash = 'B5066B7BBDFBA1293E5D15CDA3CAAEA88FBEAB35BD5B38C41C913D492AADFC4F'
  $WinSWUrl = "https://github.com/winsw/winsw/releases/download/v$WinSWVersion/WinSW.NET461.exe"
  Save-VerifiedWinSW $Destination
}

function Test-StoppedLegacyWrapperRollback {
  if ((Get-Service -Name WebMux).Status -ne 'Stopped') { throw 'Legacy migration fixture requires the confirmed stopped service.' }
  $wrapper = Join-Path $serviceDirectory 'WebMux.exe'
  $legacy = Join-Path $serviceEvidence 'legacy-winsw.exe'
  $legacyHash = 'B5066B7BBDFBA1293E5D15CDA3CAAEA88FBEAB35BD5B38C41C913D492AADFC4F'
  Save-LegacyWinSWFixture $installer $legacy
  if ((Get-FileHash -LiteralPath $legacy -Algorithm SHA256).Hash -ne $legacyHash) { throw 'Legacy wrapper fixture checksum mismatch.' }
  $bytes = [IO.File]::ReadAllBytes($legacy)
  $configPath = Join-Path $serviceDirectory 'WebMux.xml'
  $beforeDefinition = [IO.File]::ReadAllBytes($configPath)
  # Unknown bytes must not be silently replaced even while stopped.
  [IO.File]::WriteAllBytes($wrapper, $bytes + [byte[]]@(0))
  $unknownHash = (Get-FileHash -LiteralPath $wrapper -Algorithm SHA256).Hash
  $rejected = $false
  try { & $installer reconfigure } catch {
    if ($_.Exception.Message -ne 'Unrecognized installed WinSW wrapper; reconfigure did not change the service.') { throw }
    $rejected = $true
  }
  if (-not $rejected -or (Get-FileHash -LiteralPath $wrapper -Algorithm SHA256).Hash -ne $unknownHash) {
    throw 'Unknown wrapper refusal changed or accepted the executable.'
  }
  [IO.File]::WriteAllBytes($wrapper, $bytes)
  $attributes = [IO.File]::GetAttributes($configPath)
  try {
    # Fail the actual XML replace after native wrapper replacement. Require
    # restoration of the original executable, without starting the service.
    [IO.File]::SetAttributes($configPath, $attributes -bor [IO.FileAttributes]::ReadOnly)
    $rejected = $false
    try { & $installer reconfigure } catch {
      if ($_.Exception.InnerException -isnot [UnauthorizedAccessException]) { throw }
      $rejected = $true
    }
    if (-not $rejected) { throw 'Read-only definition did not refuse the migration.' }
  } finally { [IO.File]::SetAttributes($configPath, $attributes) }
  if ((Get-FileHash -LiteralPath $wrapper -Algorithm SHA256).Hash -ne $legacyHash) { throw 'Failed migration did not restore the legacy wrapper.' }
  if ([Convert]::ToBase64String([IO.File]::ReadAllBytes($configPath)) -cne [Convert]::ToBase64String($beforeDefinition)) {
    throw 'Refused legacy migration changed the definition.'
  }
  if ((Get-Service -Name WebMux).Status -ne 'Stopped' -or (Get-CimInstance Win32_Service -Filter "Name='WebMux'").StartName -ne $account) {
    throw 'Refused legacy migration changed service state or account.'
  }
  Write-Host 'Unknown-wrapper refusal and native read-only XML failure preserve the original stopped service, wrapper and account.'
}
try {
  if ($UserAccount) {
    $name = 'wmx' + [Guid]::NewGuid().ToString('N').Substring(0, 12)
    $password = ConvertTo-SecureString ('aA1!' + [Guid]::NewGuid().ToString('N') + [Guid]::NewGuid().ToString('N')) -AsPlainText -Force
    $createdAccount = New-LocalUser -Name $name -Password $password -Description 'Temporary WebMux CI service fixture'
    $fixtureAccount = $name
    $fixtureSid = $createdAccount.SID.Value
    $users = Get-LocalGroup -SID 'S-1-5-32-545'
    if (-not (Get-LocalGroupMember -Group $users | Where-Object { $_.SID.Value -eq $fixtureSid })) {
      Add-LocalGroupMember -Group $users -Member $createdAccount
    }
    $fixtureCredential = [PSCredential]::new("$env:COMPUTERNAME\$name", $password)
    $password = $null
    [IO.Directory]::CreateDirectory($serviceDirectory) | Out-Null
    Grant-FixtureAccess $root 'RX'
    Grant-FixtureAccess $serviceDirectory 'RX'
    Set-FixtureDataOwner $fixtureSid
    # Shadow only the prompt in this fixture's scope. The installed script still
    # exercises its real credential registration and password-scrubbing path.
    function Get-Credential {
      param([string]$UserName, [string]$Message)
      return $fixtureCredential
    }
    Write-QualificationPhase $serviceEvidence 'install-custom-account' 'starting'
    Install-FixtureService
  } else {
    Set-FixtureDataOwner 'S-1-5-18'
    Write-QualificationPhase $serviceEvidence 'install-system' 'starting'
    Install-FixtureService -SystemAccount
  }
  Wait-Healthy
  $accountSid = if ($UserAccount) { $fixtureSid } else { 'S-1-5-18' }
  $scm = Get-CimInstance Win32_Service -Filter "Name='WebMux'"
  if ($scm.State -ne 'Running' -or $scm.ProcessId -le 0) { throw 'Fixture service has no current running process.' }
  if ($UserAccount) {
    if ($scm.StartName -notin @(".\$fixtureAccount", "$env:COMPUTERNAME\$fixtureAccount")) { throw 'SCM selected another fixture account.' }
    $fixtureIdentity = [WebMuxServiceFixtureIdentity]::CaptureAccount($homeDirectory, $fixtureAccount, $env:COMPUTERNAME, $fixtureCredential.Password, $accountSid)
  } else {
    $fixtureIdentity = [WebMuxServiceFixtureIdentity]::Capture($homeDirectory, [int]$scm.ProcessId, $accountSid)
  }
  if ($fixtureIdentity.ReadApp() -cne $app) { throw 'Service identity could not verify its original configuration.' }
  # A successful same-account read must not grant the operator lasting access.
  $operatorDenied = $false
  try { $null = [IO.File]::ReadAllText($appFile) } catch {
    if ($_.Exception.GetBaseException() -isnot [UnauthorizedAccessException]) { throw }
    $operatorDenied = $true
  }
  if (-not $operatorDenied) { throw 'Private fixture data unexpectedly grants the installing operator access.' }
  # The anonymous-user SID is an identity mismatch, never a credential.
  $wrongAccountSid = 'S-1-5-7'
  $wrongIdentityRefused = $false
  try {
    $wrong = if ($UserAccount) {
      [WebMuxServiceFixtureIdentity]::CaptureAccount($homeDirectory, $fixtureAccount, $env:COMPUTERNAME, $fixtureCredential.Password, $wrongAccountSid)
    } else {
      [WebMuxServiceFixtureIdentity]::Capture($homeDirectory, [int]$scm.ProcessId, $wrongAccountSid)
    }
    $wrong.Dispose()
  } catch {
    if ($_.Exception.GetBaseException().Message -ne 'Fixture token has an unexpected account SID.') { throw }
    $wrongIdentityRefused = $true
  }
  if (-not $wrongIdentityRefused) { throw 'Fixture captured a service under the wrong account identity.' }

  $definition = [xml][IO.File]::ReadAllText((Join-Path $serviceDirectory 'WebMux.xml'))
  if ($definition.service.executable -ne (Join-Path $root 'bin/webmux.exe')) { throw 'Service is not using the native executable.' }
  if ($definition.service.arguments) { throw 'Native service has unexpected launch arguments.' }
  $page = Invoke-WebRequest -UseBasicParsing -Uri $url -TimeoutSec 5
  if ($page.Content -notmatch '<div id="root">') { throw 'Service did not serve the frontend.' }
  $account = (Get-CimInstance Win32_Service -Filter "Name='WebMux'").StartName
  $accountSid = if ($UserAccount) { $fixtureSid } else { 'S-1-5-18' }
  $registeredProfile = (Get-ItemProperty -LiteralPath "HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\$accountSid" -Name ProfileImagePath).ProfileImagePath
  $expectedProfile = [Environment]::ExpandEnvironmentVariables($registeredProfile)
  $expectedUser = ([Security.Principal.SecurityIdentifier]::new($accountSid)).Translate([Security.Principal.NTAccount]).Value.Split('\')[-1]
  if ($UserAccount) {
    if ($account -notin @(".\$fixtureAccount", "$env:COMPUTERNAME\$fixtureAccount")) { throw 'Service is not running under the fixture account.' }
    if ($definition.SelectSingleNode('/service/serviceaccount')) { throw 'Service account credentials remained in the XML after registration.' }
  }
  $environment = @($definition.service.env | ForEach-Object { $_.OuterXml }) -join "`n"
  $originalConfig = [IO.File]::ReadAllText((Join-Path $serviceDirectory 'WebMux.xml'))
  $rejected = $false
  # Copy only service scripts so preflight sees a missing Go binary without
  # touching the executable used by the running service.
  $missingRoot = Join-Path $serviceEvidence 'missing-runtime'
  Copy-Item -LiteralPath (Join-Path $root 'service') -Destination $missingRoot -Recurse -Force
  try { & (Join-Path $missingRoot 'windows-service.ps1') reconfigure } catch {
    if ($_.Exception.Message -notmatch 'native server is missing') { throw }
    $rejected = $true
  } finally { Remove-Item -LiteralPath $missingRoot -Recurse -Force }
  if (-not $rejected) { throw 'Reconfigure accepted a missing backend.' }
  if ([IO.File]::ReadAllText((Join-Path $serviceDirectory 'WebMux.xml')) -cne $originalConfig) { throw 'Failed preflight changed the definition.' }
  if ((Get-Service -Name WebMux).Status -ne 'Running') { throw 'Failed preflight stopped the service.' }
  Write-QualificationPhase $serviceEvidence 'reconfigure-rollback' 'starting'
  Test-RunningLegacyWrapperRefusal
  Test-ReconfigureRollback
  Write-QualificationPhase $serviceEvidence 'reconfigure' 'starting'
  & $installer reconfigure
  Wait-Healthy
  $reconfigured = [xml][IO.File]::ReadAllText((Join-Path $serviceDirectory 'WebMux.xml'))
  if ((@($reconfigured.service.env | ForEach-Object { $_.OuterXml }) -join "`n") -cne $environment) {
    throw 'Reconfigure changed the installed environment.'
  }
  if ((Get-CimInstance Win32_Service -Filter "Name='WebMux'").StartName -ne $account) { throw 'Reconfigure changed the service account.' }
  Write-QualificationPhase $serviceEvidence 'terminal-transcript-shutdown' 'starting'
  $shutdownReceipt = Join-Path $serviceEvidence 'terminal-shutdown.json'
  & node (Join-Path $PSScriptRoot 'smoke-windows-service-shutdown.mts') $homeDirectory "$port" $installer $expectedProfile $expectedUser $installerProfile $shutdownReceipt
  if ($LASTEXITCODE -ne 0) { throw 'Native service terminal/transcript shutdown checks failed.' }
  $transcript = Get-Content -LiteralPath $shutdownReceipt -Raw | ConvertFrom-Json
  if ($transcript.version -ne 1) { throw 'Invalid terminal shutdown receipt.' }
  $fixtureIdentity.AssertTranscript($transcript.session_id, $transcript.marker, [int]$transcript.lines)
  Write-Host 'The actual service identity verified every acknowledged transcript line and the shutdown footer.'
  $reachable = $false
  try { $null = Invoke-WebRequest -UseBasicParsing -Uri "$url/api/health" -TimeoutSec 2; $reachable = $true } catch { }
  if ($reachable) { throw 'Service listener survived stop.' }
  Write-QualificationPhase $serviceEvidence 'legacy-wrapper-rollback' 'starting'
  Test-StoppedLegacyWrapperRollback
  # Model a stopped service whose XML still references the removed Node backend.
  $configPath = Join-Path $serviceDirectory 'WebMux.xml'
  $stale = [xml][IO.File]::ReadAllText($configPath)
  $stale.SelectSingleNode('/service/executable').InnerText = 'node.exe'
  $stale.SelectSingleNode('/service/arguments').InnerText = '"' + (Join-Path $root 'backend/dist/index.js') + '"'
  $stale.Save($configPath)
  Write-QualificationPhase $serviceEvidence 'reconfigure' 'starting'
  & $installer reconfigure
  if ((Get-Service -Name WebMux).Status -ne 'Stopped') { throw 'Reconfigure started a previously stopped service.' }
  if ((Get-FileHash -LiteralPath (Join-Path $serviceDirectory 'WebMux.exe') -Algorithm SHA256).Hash -ne '362B15AF2F8914E56F79B47F464B3ED3B51E11C7ABA13A3D33CB536E7E0CDB69') {
    throw 'Stopped legacy migration did not install the verified current wrapper.'
  }
  if (@(Get-ChildItem -LiteralPath $serviceDirectory -Filter 'WebMux-*.exe.*').Count -ne 0) { throw 'Completed wrapper migration retained staging/rollback files.' }
  $native = [xml][IO.File]::ReadAllText($configPath)
  if ($native.service.executable -ne (Join-Path $root 'bin/webmux.exe') -or $native.service.arguments) { throw 'Reconfigure did not replace the legacy launch command.' }
  if ((Get-CimInstance Win32_Service -Filter "Name='WebMux'").StartName -ne $account) { throw 'Migration changed the service account.' }
  & $installer start
  Wait-Healthy
  if ($fixtureIdentity.ReadApp() -cne $app) { throw 'Service changed operator configuration.' }
  if (-not $fixtureIdentity.AuthExists()) { throw 'Service did not initialize authentication.' }
} catch {
  $primaryFailure = $_
  Save-ServiceDiagnostics
  # Capture startup evidence before cleanup removes the private fixture. Never
  # print the service XML: registration temporarily writes credentials there.
  $failure = $primaryFailure
  try {
    Get-CimInstance Win32_Service -Filter "Name='WebMux'" |
      Select-Object Name, State, StartName, ExitCode, ServiceSpecificExitCode |
      Format-List | Out-Host
    Get-WinEvent -FilterHashtable @{
      LogName = 'System'; ProviderName = 'Service Control Manager'
      StartTime = [DateTime]::Now.AddMinutes(-5)
    } -ErrorAction SilentlyContinue |
      Where-Object { $_.Message -match 'WebMux' } |
      Select-Object -First 10 TimeCreated, Id, Message | Format-List | Out-Host
  } catch {
    Write-Warning "Could not collect service fixture diagnostics: $($_.Exception.Message)"
  }
  throw $failure
} finally {
  try {
    try {
      if (Get-Service -Name WebMux -ErrorAction SilentlyContinue) {
        Save-ServiceDiagnostics
        Write-QualificationPhase $serviceEvidence 'service-uninstall' 'starting'
        & $installer uninstall
        if ($fixtureIdentity -and $fixtureIdentity.ReadApp() -cne $app) {
          throw 'Service uninstall removed or changed runtime configuration.'
        }
      }
      if (-not (Get-Service -Name WebMux -ErrorAction SilentlyContinue)) {
        if (Test-Path -LiteralPath $serviceDirectory) { Remove-Item -LiteralPath $serviceDirectory -Recurse -Force }
      }
    } finally {
      try {
        if (-not (Get-Service -Name WebMux -ErrorAction SilentlyContinue)) {
          $homeRemoved = $false
          if ($fixtureIdentity) {
            $fixtureIdentity.RemoveHome()
            $homeRemoved = $true
          } else {
            # Retain inaccessible data and its account when no service token was
            # captured. Never widen a private DACL just to make cleanup pass.
            try {
              if (Test-Path -LiteralPath $homeDirectory -ErrorAction Stop) { Remove-Item -LiteralPath $homeDirectory -Recurse -Force }
              $homeRemoved = $true
            } catch {
              Write-Warning 'Uncaptured private fixture data retained for service-identity recovery.'
            }
          }
          if ($fixtureAccount -and $homeRemoved) {
            & icacls.exe $root /remove:g "*$fixtureSid" /T /Q | Out-Null
            if ($LASTEXITCODE -ne 0) { throw 'Could not remove fixture account permissions from the installed payload.' }
            Remove-LocalUser -Name $fixtureAccount
            if (Get-LocalUser -Name $fixtureAccount -ErrorAction SilentlyContinue) { throw 'Fixture account survived cleanup.' }
          }
        }
      } finally {
        if ($fixtureIdentity) { $fixtureIdentity.Dispose(); $fixtureIdentity = $null }
        $fixtureCredential = $null
      }
    }
  } catch {
    if (-not $primaryFailure) { throw }
    # Preserve the original smoke error even if secondary cleanup also fails.
    Write-Warning 'Fixture cleanup also failed; the original service smoke failure is preserved.'
    try {
      @{ state = 'failed'; error_type = $_.Exception.GetType().Name } |
        ConvertTo-Json | Set-Content -LiteralPath (Join-Path $serviceEvidence 'cleanup-access.json')
    } catch { Write-Warning 'Could not retain the secondary cleanup status.' }
  }
}
if (Get-Service -Name WebMux -ErrorAction SilentlyContinue) { throw 'Service registration survived uninstall.' }
Write-Host "Native Windows service passed: install, HTTP/UI, stop, start, preserved config and uninstall (custom account: $UserAccount)."

Write-QualificationPhase $serviceEvidence 'service-smoke' 'passed'
