# Retained native daemon status projection

The fleet custody pass recovered original Puck commit
`2bff5184525c7ddbe5d6fc26feac9badcbc131f9`, missing from the local object store.
Its exact ref is now additionally retained under a dated madmax custody ref.
Original source refs and worktrees remain unchanged. The patch adds a fresh
per-session daemon status read that reviewed main428f300f did not implement.

This ports only that top status patch. Its parentddadd505 asynchronous idle
reader remains retained for a separate disposition; it is not silently imported.
Current953 negotiated notification suppression, original32 in-request bound,
message/JSON/identity/authorization/no-replay/uncertainty controls and deadlines
remain intact. The sole patch-context adjustment inserts the original status
unit test before the current fixture, preserving its later lifecycle cleanup.

An owner/private-filtered fresh `thread/read` may expose only recognized active,
idle, notLoaded or systemError status. Missing/malformed/future types remain
unknown. Catalog status stays unknown, serialized catalog identities/selections
remain unchanged, reachability stays unknown, and no transcript or terminal
output becomes evidence. This is a point-in-time daemon observation, not a
continuous execution/progress observer or proof of queued work completion.

[Source and control bindings](source-controls.json) retain original-main HTTP
negative and candidate positives. The original fixture assertion fails on
unchanged main428f300f because status remains unknown. The candidate passes
projection/identity/privacy and original notification controls under Go race.
Actual owned never-run thread metadata controls pass on LinuxAMD64 with race,
LinuxARM64 and macOSARM64 with installed Codex0.174.0. ARM64 tests execute natively
from madmax-crossbuilt binaries; no compilation occurs on Puck. Installed service
PIDs remain unchanged; no personal daemon/authentication or model turn is used.
Those native metadata checks do not substitute for a full enrolled native
common-API consumer/recovery/upgrade acceptance run.

Full current-head Make, hosted native checks, source review/main integration,
all original803/895/816 acceptance and every release gate remain required.
No issue closure or release readiness is claimed.
