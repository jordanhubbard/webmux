[CmdletBinding()]
param(
  [string]$ServiceScript,
  [string]$NodeExecutable = (Get-Command node -CommandType Application -ErrorAction Stop | Select-Object -First 1).Source,
  [string]$OutputDirectory,
  [ValidateSet('success', 'expiry', 'persistent-expiry', 'gateway-502', 'gateway-503', 'gateway-504', 'persistent-gateway-504', 'checksum', 'not-found', 'oversize', 'slow-body', 'redirect-host', 'redirect-scheme', 'redirect-loop')]
  [string[]]$Cases = @('success', 'expiry', 'persistent-expiry', 'gateway-502', 'gateway-503', 'gateway-504', 'persistent-gateway-504', 'checksum', 'not-found', 'oversize', 'slow-body', 'redirect-host', 'redirect-scheme', 'redirect-loop'),
  [string]$SmokeScript
)
$ErrorActionPreference = 'Stop'
# Windows PowerShell can evaluate optional defaults before PSScriptRoot is set.
# Resolve definition-relative paths in the body, retaining original positions.
if (-not $PSBoundParameters.ContainsKey('ServiceScript')) { $ServiceScript = Join-Path $PSScriptRoot '../webmux/service/windows-service.ps1' }
if (-not $PSBoundParameters.ContainsKey('SmokeScript')) { $SmokeScript = Join-Path $PSScriptRoot 'smoke-native-service.ps1' }
# Load the utility module belonging to this interpreter explicitly. The 5.1
# control runs as a child of pwsh and must use its own built-in hash provider.
Import-Module (Join-Path $PSHOME 'Modules/Microsoft.PowerShell.Utility') -ErrorAction Stop
$hashCommand = Get-Command Get-FileHash -ErrorAction Stop
Write-Host "Download controls: PowerShell $($PSVersionTable.PSVersion); SHA256 provider $($hashCommand.Source)."
$fixture = Join-Path ([IO.Path]::GetTempPath()) "WinSW fetch & spaces [$([Guid]::NewGuid())]"
[IO.Directory]::CreateDirectory($fixture) | Out-Null
$server = $null
$serverOutput = [IO.Path]::GetTempFileName()
$serverError = [IO.Path]::GetTempFileName()
$observations = [Collections.Generic.List[object]]::new()
$legacyControls = [ordered]@{ passed = $false; cases = @() }
function Assert-True($Value, [string]$Message) { if (-not $Value) { throw $Message } }
function Wait-Fixture([scriptblock]$Condition) {
  $clock = [Diagnostics.Stopwatch]::StartNew()
  while (-not (& $Condition)) {
    if ($clock.Elapsed.TotalSeconds -gt 10) { throw 'Owned HTTP fixture did not become ready.' }
    Start-Sleep -Milliseconds 20
  }
}
try {
  $tokens = $null; $parseErrors = $null
  $ast = [Management.Automation.Language.Parser]::ParseFile((Resolve-Path -LiteralPath $ServiceScript).Path, [ref]$tokens, [ref]$parseErrors)
  Assert-True ($parseErrors.Count -eq 0) 'Service script has parse errors.'
  $functions = @($ast.FindAll({ param($node)
    $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Save-VerifiedWinSW'
  }, $true))
  Assert-True ($functions.Count -eq 1) 'Expected exactly one shipped download function.'
  # Execute this trusted repository function verbatim, never the script's
  # administrator/action dispatch. Only fixture-local URLs/hashes are substituted.
  . ([scriptblock]::Create($functions[0].Extent.Text))
  $smokeAst = [Management.Automation.Language.Parser]::ParseFile((Resolve-Path -LiteralPath $SmokeScript).Path, [ref]$tokens, [ref]$parseErrors)
  Assert-True ($parseErrors.Count -eq 0) 'Service smoke script has parse errors.'
  $loaders = @($smokeAst.FindAll({ param($node)
    $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Save-LegacyWinSWFixture'
  }, $true))
  Assert-True ($loaders.Count -eq 1) 'Expected exactly one legacy fixture loader.'
  . ([scriptblock]::Create($loaders[0].Extent.Text))
  $controlledInstaller = Join-Path $fixture 'controlled-installed-service.ps1'
  $legacyDestination = Join-Path $fixture 'legacy-control.exe'
  $source = @'
function Save-VerifiedWinSW([string]$Destination) {
  if ($WinSWVersion -ne '2.12.0' -or
      $WinSWHash -ne 'B5066B7BBDFBA1293E5D15CDA3CAAEA88FBEAB35BD5B38C41C913D492AADFC4F' -or
      $WinSWUrl -ne 'https://github.com/winsw/winsw/releases/download/v2.12.0/WinSW.NET461.exe') {
    throw 'Legacy fixture changed its pinned source or checksum.'
  }
  [IO.File]::WriteAllText($Destination, 'original-legacy-pins')
}
throw 'Installer lifecycle must never run while loading the fixture downloader.'
'@
  [IO.File]::WriteAllText($controlledInstaller, $source)
  Save-LegacyWinSWFixture $controlledInstaller $legacyDestination
  Assert-True ((Get-Content -LiteralPath $legacyDestination -Raw) -eq 'original-legacy-pins') 'Legacy fixture did not invoke the installed downloader with its original pins.'
  $legacyControls.cases += 'installed-function-and-original-pins-without-lifecycle'
  foreach ($invalid in @('missing', 'malformed', 'duplicate')) {
    $source = switch ($invalid) {
      'missing' { "throw 'Installer lifecycle unexpectedly executed.'" }
      'malformed' { 'function Save-VerifiedWinSW {' }
      'duplicate' { "function Save-VerifiedWinSW { throw 'ambiguous' }; function Save-VerifiedWinSW { throw 'ambiguous' }" }
    }
    [IO.File]::WriteAllText($controlledInstaller, $source)
    $refused = $false
    try { Save-LegacyWinSWFixture $controlledInstaller $legacyDestination } catch {
      Assert-True ($_.Exception.Message -like 'Legacy fixture*') 'Invalid loader source reached lifecycle/download execution.'
      $refused = $true
    }
    Assert-True $refused 'Invalid fixture downloader was accepted.'
    Assert-True ((Get-Content -LiteralPath $legacyDestination -Raw) -eq 'original-legacy-pins') 'Invalid loader source changed the retained destination.'
    $legacyControls.cases += $invalid
  }
  $legacyControls.passed = $true
  Write-Host 'Legacy fixture loader passed: installed function, unchanged pins, no lifecycle dispatch and invalid-source refusal.'
  $WinSWVersion = '2.14.2'
  $ready = Join-Path $fixture 'ready.json'
  $fixtureScript = Join-Path $PSScriptRoot 'winsw-download-fixture.mts'
  $server = Start-Process -FilePath $NodeExecutable -ArgumentList @("`"$fixtureScript`"", "`"$ready`"") -PassThru -RedirectStandardOutput $serverOutput -RedirectStandardError $serverError
  Wait-Fixture { Test-Path -LiteralPath $ready }
  $config = Get-Content -LiteralPath $ready -Raw | ConvertFrom-Json
  $WinSWHash = $config.hash
  $base = "http://127.0.0.1:$($config.port)"
  foreach ($case in $Cases) {
    $WinSWUrl = "$base/$case/release?retained=baseline"
    $destination = Join-Path $fixture "$case.exe"
    # Every failure must preserve an existing useful destination and remove an
    # unverified partial. The success cases start with no destination.
    $success = $case -in @('success', 'expiry', 'gateway-502', 'gateway-503', 'gateway-504')
    if (-not $success) { [IO.File]::WriteAllText($destination, 'existing-wrapper') }
    [IO.File]::WriteAllText("$destination.download", 'unverified old partial')
    $captured = [Collections.Generic.List[string]]::new()
    $failure = $null
    $clock = [Diagnostics.Stopwatch]::StartNew()
    try {
      & { Save-VerifiedWinSW $destination } *>&1 | ForEach-Object { $captured.Add($_.ToString()) }
    } catch { $failure = $_.Exception.Message }
    $elapsed = $clock.Elapsed.TotalSeconds
    $text = ($captured -join "`n") + [string]$failure
    Assert-True (-not $text.Contains($config.secret)) "Authorization material leaked in $case diagnostics."
    Assert-True (-not $text.Contains('?jwt=')) "Signed URL leaked in $case diagnostics."
    Assert-True (-not (Test-Path -LiteralPath "$destination.download")) "Partial remained after $case."
    $stats = Invoke-RestMethod -Uri "$base/stats" -TimeoutSec 5
    $origin = @($stats.$case | Where-Object { $_.kind -eq 'release' })
    $retry = $case -in @('expiry', 'persistent-expiry', 'gateway-502', 'gateway-503', 'gateway-504', 'persistent-gateway-504')
    $expectedRequests = if ($retry) { 2 } elseif ($case -eq 'redirect-loop') { 6 } else { 1 }
    Assert-True ($origin.Count -eq $expectedRequests) "Unexpected request count for $case`: $($origin.Count)."
    if ($success) {
      Assert-True ($null -eq $failure) "Verified download failed for $case`: $failure"
      Assert-True ((Get-FileHash -LiteralPath $destination -Algorithm SHA256).Hash -eq $WinSWHash) "Wrong installed bytes for $case."
    } else {
      Assert-True ($null -ne $failure) "Failure was accepted for $case."
      Assert-True ((Get-Content -LiteralPath $destination -Raw) -eq 'existing-wrapper') "Existing destination changed for $case."
    }
    Assert-True (@($origin | Where-Object { -not $_.retained -or -not $_.noCache }).Count -eq 0) 'Original query/cache policy was lost.'
    Assert-True (-not $origin[0].fresh) 'First request silently changed source identity.'
    if ($retry) { Assert-True $origin[1].fresh 'Retry did not request a fresh release URL.' }
    if ($case -eq 'expiry') { Assert-True ($text.Contains('"jwt_exp":101')) 'Expired authorization diagnostic was lost.' }
    if ($case -eq 'persistent-expiry') { Assert-True ($failure -like '*HTTP 618*') 'Persistent expiry was misclassified.' }
    if ($case -eq 'persistent-gateway-504') { Assert-True ($failure -like '*HTTP 504*') 'Persistent gateway failure was misclassified.' }
    if ($case -eq 'checksum') { Assert-True ($failure -like '*checksum verification failed*') 'Corrupt content was not refused by hash.' }
    if ($case -eq 'not-found') { Assert-True ($failure -like '*HTTP 404*') 'Other HTTP failure was misclassified.' }
    if ($case -like 'redirect-*') { Assert-True ($failure -like '*redirect*') 'Unexpected redirect was accepted.' }
    if ($case -eq 'slow-body') { Assert-True ($elapsed -ge 25 -and $elapsed -lt 40) 'Whole-body deadline was not enforced.' }
    $observations.Add([ordered]@{case = $case; requests = $origin.Count; expectedSuccess = $success; elapsedSeconds = $elapsed; diagnostics = @($captured); refused = $null -ne $failure})
  }
  Write-Host 'WinSW download controls passed: expiry and gateway retries, bounds, checksum, privacy, cleanup and destination preservation.'
} finally {
  if ($OutputDirectory -and $null -ne $server -and -not $server.HasExited -and $base) {
    try {
      $requests = Invoke-RestMethod -Uri "$base/stats" -TimeoutSec 5
      [IO.Directory]::CreateDirectory($OutputDirectory) | Out-Null
      [IO.File]::WriteAllText((Join-Path $OutputDirectory 'requests.json'), (ConvertTo-Json -InputObject $requests -Depth 6))
    } catch { <# Preserve the original failure and settle the owned server. #> }
  }
  if ($null -ne $server -and -not $server.HasExited) {
    $server.Kill()
    Assert-True ($server.WaitForExit(5000)) 'Owned HTTP fixture did not terminate.'
  }
  if ($OutputDirectory) {
    [IO.Directory]::CreateDirectory($OutputDirectory) | Out-Null
    [IO.File]::WriteAllText((Join-Path $OutputDirectory 'download-controls.json'), (ConvertTo-Json -InputObject @($observations) -Depth 6))
    [IO.File]::WriteAllText((Join-Path $OutputDirectory 'legacy-fixture-controls.json'), (ConvertTo-Json -InputObject $legacyControls -Depth 6))
    Copy-Item -LiteralPath $serverOutput -Destination (Join-Path $OutputDirectory 'server.out')
    Copy-Item -LiteralPath $serverError -Destination (Join-Path $OutputDirectory 'server.err')
  }
  Remove-Item -LiteralPath $fixture -Recurse -Force
  Remove-Item -LiteralPath $serverOutput, $serverError -Force
}
