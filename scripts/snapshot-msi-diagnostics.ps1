# Run only in an owned, deadline-bounded process on a disposable CI runner.
# Retain known fixture logs, never credentials, command lines or service accounts.
param([Parameter(Mandatory)][string]$DiagnosticsDirectory,
      [string]$ProgramDataRoot = $env:ProgramData)
$ErrorActionPreference = 'Stop'
$destination = Join-Path $DiagnosticsDirectory 'interrupted-service'
New-Item -ItemType Directory -Path $destination -Force | Out-Null
Get-CimInstance Win32_Service -Filter "Name='WebMux'" -OperationTimeoutSec 10 |
  Select-Object Name, State, ExitCode, ServiceSpecificExitCode |
  ConvertTo-Json | Set-Content (Join-Path $destination 'service-status.json')
$directories = @((Join-Path $ProgramDataRoot 'WebMux'))
$directories += @(Get-ChildItem -LiteralPath $ProgramDataRoot -Directory -Filter 'webmux-service-smoke-*' |
  Where-Object { -not ($_.Attributes -band [IO.FileAttributes]::ReparsePoint) } |
  ForEach-Object { Join-Path $_.FullName 'logs' })
$index = 0
$access = @()
foreach ($directory in $directories) {
  $index++
  try {
    $entry = Get-Item -LiteralPath $directory -Force -ErrorAction Stop
    if ($entry.Attributes -band [IO.FileAttributes]::ReparsePoint) { continue }
    Get-ChildItem -LiteralPath $directory -File -Filter '*.log' -ErrorAction Stop |
      Where-Object { -not ($_.Attributes -band [IO.FileAttributes]::ReparsePoint) } |
      ForEach-Object { Get-Content -LiteralPath $_.FullName -Tail 200 -ErrorAction Stop | Set-Content (Join-Path $destination "$index-$($_.Name)") }
    $access += @{ index = $index; state = 'readable' }
  } catch {
    # Interrupted fixtures may have no retained service-identity token. Report
    # access state without taking ownership or hiding the original smoke error.
    $cause = $_.Exception.GetBaseException()
    $denied = $_.CategoryInfo.Category -in @('PermissionDenied', 'SecurityError') -or $cause -is [UnauthorizedAccessException] -or ($cause.HResult -band 65535) -eq 5
    $state = if ($denied) { 'access-denied' } elseif ($_.CategoryInfo.Category -eq 'ObjectNotFound') { 'missing' } else { 'unavailable' }
    $access += @{ index = $index; state = $state; error_type = $_.Exception.GetType().Name }
  }
}
ConvertTo-Json -InputObject @($access) | Set-Content -LiteralPath (Join-Path $destination 'log-access.json')
