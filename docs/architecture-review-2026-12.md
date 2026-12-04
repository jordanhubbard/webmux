# Architectural review: programmability and observability (2026-12)

Source-grounded audit of WM-R01..R14. Tracking stays in GitHub issues and
[`roadmap.md`](roadmap.md); this file is the assessment and disposition record,
not a second backlog. Claims are from reading the source at `main` (8423dea8)
unless marked *measured* or *unverified*.

## Baseline (Linux x86_64, Go 1.27.4, warm module cache)

| Item | Result |
|---|---|
| First-party Go (non-test) | about 42k lines; `httpapi` 8.2k, `session` 5.0k, `recovery` 4.8k, `browser` 3.0k, `coordination` 2.9k |
| Vendored Go (`thirdparty/vt`, `ultraviolet`) | about 43k lines, separate modules |
| Frontend runtime deps | 8 (react, react-dom, xterm + 3 addons, noVNC, guacamole) |
| `go build ./...` | 10.6 s *measured* |
| `go test ./internal/{httpapi,session,coordination}` | 46 s *measured* |
| `go test ./...` (main module, partially cached) | 48 s *measured* |
| Browser/E2E, full CI, release, idle RSS, input latency | **not measured** (needs Node 24, Playwright, native hosts) |

## State ownership (verified in source)

| Concern | Owner |
|---|---|
| Session lifecycle, viewers, scrollback | `internal/session` `Broker`; providers are a 4-method `process` interface (`Read/Write/Close/Resize/Wait`) selected by transport in `terminal/launcher.go` (`exec`, `mosh`, `ssh`) |
| Recovery of native agents (Claude, Codex, Cursor, OpenCode) | `internal/recovery` (about 4.8k lines, 33 test files) |
| Desktop (VNC/RDP) | `internal/desktop`, `guacamole`, `netguard` |
| Coordination ledger, claims, reservations | `internal/coordination`, client `coordinationclient`, MCP `coordinationmcp` (2 tools) |
| MAC convergence | `maccoord`, `macbridge` (roadmap #664 and sub-issues) |
| Federation, discovery | `httpapi` federation routes, `internal/discovery` |
| Audit | `internal/storage` JSONL |

## Duplication findings

- Two session-visibility paths: REST list plus per-session viewer WebSocket events. R03 adds a third (owner feed) but derives it from the same broker transitions, so it does not add a second source of truth.
- The agent-facing coordination instructions are one large inline string in `coordinationmcp`, separate from the CLI help and docs. No machine-readable contract ties them together (addressed by R01 catalog, later R09).
- Frontend timers (`App` servers directory, `ServersDialog` discovery, `MacBridgePanel`, `Workspace` managed clients, `AgentWorkspace` agent sessions) poll domains the event feed does not carry: agent sessions are excluded from it by design and the others are not session lifecycle. They are not duplicates, so migrating them to the feed would need new event domains, not just a client. (An earlier draft of this review said otherwise; that was wrong.)

## Disposition matrix

| Req | Class | Evidence | Disposition |
|---|---|---|---|
| R01 API discovery | MISSING | no OpenAPI, `/api/help`, `/llms.txt`; 98 hand-registered routes | **Implemented**: single catalog (9 operations) rendering `/api/openapi.json`, `/api/help`, `/llms.txt`; route drift test over all registered routes (116 others on an explicit undocumented allowlist); no new dependency |
| R02 CLI | PARTIAL | `coordinate`, `usb-forward` only | **Implemented read-only slice**: `session list/inspect/wait`, `events`. `session send` (durable inbox message, never terminal input), `session create` (template, saved host or local; no password flag), `session terminate` and `session input` added. They use the same owner bearer authority as the REST/WebSocket calls the browser makes; session-scoped coordination credentials are still never consulted. |
| R03 Events | MISSING | no stream; audit JSONL and coordination cursors exist | **Implemented**: `GET /api/events` SSE, per-owner seq, epoch, ring 1024, bounded subscribers. `coordination.message` / `coordination.receipt` added (content-free). |
| R04 Program status | PARTIAL | vendored emulator parsed OSC 7501 but nothing consumed it | **Implemented**: broker extractor, `program_status` on session JSON/events/CLI/tile badge. Transport passthrough unqualified |
| R05 Resume (OSC 7577) | Native resume COMPLETE; protocol MISSING | `internal/recovery` | **Defer.** Spec 0.5 needs a per-pane token and MAC; remote sessions cannot verify it. Existing adapters already cover Claude/Codex |
| R06 Provider consolidation | PARTIAL | small `process` interface; no capability metadata | **Defer** code change; expose read-only capability flags via R01 when a client needs them. Interface is already minimal |
| R07 Workspace templates | PARTIAL | `templates` is a launch catalog; layout API exists | **Defer** until R02 write operations exist |
| R08 Navigator/attention | PARTIAL | minimap, agent workspace, coordination dialog | **Defer**; frontend can adopt the event feed first |
| R09 Skill/MCP | PARTIAL | 2 MCP tools, large inline prompt | **Defer**; generate from R01 catalog after it lands |
| R10 Hooks | MISSING | no hooks/webhooks | **Defer.** `webmux events --json` already supports external scripting without a new execution surface |
| R11 Port forwarding | MISSING (USB only) | no session TCP forwarding | **Defer/likely reject**: new listener and SSRF surface; SSH `-L` by users covers it |
| R12 Terminal perf | UNMEASURED | xterm 6, search addon, scrollback 5000, no WebGL addon | **Defer** until a measured bottleneck exists |
| R13 Mobile/PWA | MISSING | viewport meta only, no manifest/service worker | **Defer**; no sensitive-content caching design yet |
| R14 FreeBSD | PARTIAL | `freebsd` allowed in `session/recovery.go`; BSD files in vendored ultraviolet; no CI, rc.d | **Defer**; needs a FreeBSD host to qualify, not a compile check |

## Known gaps in what was implemented

- OSC 7501 through tmux needs `allow-passthrough` (3.3+) and mosh likely drops it (*unverified*). Status works for direct local and SSH PTYs; tmux/mosh/Windows ConPTY paths are not qualified.
- The vendored `tuios.dev/progstatus` library claims Rex spec revision 0.2; the current spec is 0.4 (2026-10-10). Every limit and state matched in the text reviewed, but the 0.3/0.4 changes were not seen. The Rex pages state no license; no Rex implementation code was used.
- The browser has no consumer of the feed: it already gets live session and program-status updates over the per-session viewer WebSocket, and its timers poll domains the feed does not carry (see Duplication findings). A fetch-based SSE client is only worth building if a consumer appears, because `EventSource` cannot send bearer headers.
- Event feed is transient and per-owner; `session.disconnected` is emitted only on revocation paths. Exit emits `session.exited`.
- Tests live beside Go packages, following the repository's existing layout, not under `tests/`.

## Escalations (none are blocking)

- Default CLI server is `http://127.0.0.1:8080` (README Quick Start default).
- Per-owner (not per-server) event sequence numbers are part of the public contract from this point.
