param(
  [Parameter(Mandatory)][AllowEmptyCollection()][object[]]$Timings,
  [Parameter(Mandatory)][string]$TracePath
)

$startsByPID = @{}
$startsByParent = @{}
$stopBySequence = @{}
Get-WinEvent -Path $TracePath -Oldest | Where-Object {
  $_.ProviderName -eq 'Microsoft-Windows-Kernel-Process' -and $_.Id -in 1, 2
} | ForEach-Object {
  $xml = [xml]$_.ToXml()
  $data = @{}
  foreach ($field in $xml.Event.EventData.Data) { $data[$field.Name] = [string]$field.'#text' }
  if ($data.ImageName -notmatch '(?:^|[\\/])git\.exe$' -or -not $data.ProcessID -or -not $data.ProcessSequenceNumber) { return }
  $time = [DateTimeOffset]::new($_.TimeCreated.ToUniversalTime()).ToUnixTimeMilliseconds()
  if ($_.Id -eq 1) {
    $start = @{ pid = [uint32]$data.ProcessID; time = $time; sequence = $data.ProcessSequenceNumber }
    $startsByPID[$data.ProcessID] = @($startsByPID[$data.ProcessID]) + $start
    if ($data.ParentProcessSequenceNumber) {
      $startsByParent[$data.ParentProcessSequenceNumber] = @($startsByParent[$data.ParentProcessSequenceNumber]) + $start
    }
  } else {
    $stopBySequence[$data.ProcessSequenceNumber] = @{
      time = $time
      cpuCycles = [uint64]$data.CPUCycleCount
      readOperations = [uint64]$data.ReadOperationCount
      hardFaults = [uint64]$data.HardFaultCount
    }
  }
}

foreach ($entry in $Timings) {
  $timing = $entry.timing
  $root = $timing.windows_process
  if (-not $root.pid -or -not $root.created_unix_ms) { continue }
  $created = [long]$root.created_unix_ms
  $exited = $created + $root.elapsed_ns / 1e6
  $roots = @($startsByPID[[string]$root.pid] | Where-Object {
    $_ -and [Math]::Abs($_.time - $created) -lt 100
  })
  $children = @()
  if ($roots.Count -eq 1) {
    # Process sequence numbers bind descendants and their exits across PID reuse.
    $children = @(foreach ($child in $startsByParent[$roots[0].sequence]) {
      if (-not $child) { continue }
      $stop = $stopBySequence[$child.sequence]
      [ordered]@{
        pid = $child.pid
        startFromRootMs = $child.time - $created
        elapsedMs = if ($stop) { $stop.time - $child.time } else { $null }
        stopFromRootExitMs = if ($stop) { [Math]::Round($stop.time - $exited, 1) } else { $null }
        cpuCycles = if ($stop) { $stop.cpuCycles } else { $null }
        readOperations = if ($stop) { $stop.readOperations } else { $null }
        hardFaults = if ($stop) { $stop.hardFaults } else { $null }
      }
    })
  }
  [ordered]@{
    test = $entry.test
    phase = $timing.phase
    outcome = $timing.outcome
    pid = [uint32]$root.pid
    rootStartObserved = $roots.Count -eq 1
    children = $children
  }
}
