# WebMux Architecture

## Overview

WebMux is a browser-based remote workspace built as a React frontend and Go backend. REST manages configuration and session lifecycle; WebSockets carry interactive terminal, VNC, and RDP traffic.

## Component Diagram

```
Browser                                WebMux Host
┌──────────────────────────┐           ┌──────────────────────────────────┐
│ React application        │   HTTP    │ Go HTTP REST API                 │
│ ├ Terminal workspace     │◄─────────►│ ├ auth, users, config, hosts    │
│ │ └ xterm.js tiles       │           │ └ terminal/VNC/RDP/agent state │
│ ├ Desktop workspace      │ WebSocket │                                  │
│ │ ├ VNC client           │◄─────────►│ Session brokers and proxies      │
│ │ └ Guacamole RDP client │           │ ├ PTY/ConPTY: SSH, mosh, exec     │
│ ├ Agent workspace        │           │ ├ VNC WebSocket proxy           │
│ └ Navigation and dialogs │           │ └ guacd RDP proxy               │
└──────────────────────────┘           │                                  │
                                       │ YAML/JSONL persistence           │
                                       └───────────────┬──────────────────┘
                                                       ▼
                                         Remote hosts and tmux sessions
```

## Backend Services

The server lives in `webmux/server/`, with its entry point in `cmd/webmux`.

| Go package | Responsibility |
|------------|----------------|
| `internal/httpapi` | REST routing, authentication middleware, terminal and desktop WebSockets |
| `internal/session` | Session lifecycle, layout, viewer focus, scrollback and transcripts |
| `internal/desktop` | VNC/RDP session lifecycle, ownership and persisted state |
| `internal/terminal` | SSH/mosh/exec launch planning and Unix PTY/Windows ConPTY processes |
| `internal/auth` | Accounts, password verification, tokens and WebSocket tickets |
| `internal/agent` | tmux discovery, access policy and agent status |
| `internal/config`, `internal/storage` | Runtime configuration, atomic state writes and audit logging |
| `internal/guacamole`, `internal/netguard` | RDP protocol handling and validated desktop destinations |

## Frontend Components

| Component | Responsibility |
|-----------|---------------|
| **App** | Auth lifecycle, workspace routing, config loading, top-level state |
| **TopBar** | Workspace navigation, terminal controls, settings gear, auth countdown, account administration |
| **SettingsDialog** | Structured editing for allowlisted runtime configuration |
| **Workspace** | Terminal grid, session CRUD, movement, minimization, themes, lock, and auto-scroll |
| **GraphicsWorkspace** | Shared grid and fullscreen flows for VNC and RDP sessions |
| **AgentWorkspace** | Lists agent tmux sessions and hosts attach and scratch terminals |
| **Tile** | Terminal chrome (title, status, controls), border/focus styling |
| **Terminal** | xterm.js instance, WebSocket connection, resize handling |
| **ConnectionDialog** | Host selection, auth method, transport choice |
| **LoginPage** | Bootstrap and login flows |
| **InputBroadcastContext** | "Type to All" broadcast mode state and routing |

## Data Flow

1. User creates session via ConnectionDialog -> POST `/api/sessions`
2. The session broker resolves the host and starts a PTY through the terminal launcher
3. Frontend opens WebSocket to `/api/term/:id`
4. The session package tracks the viewer and assigns focus
5. Terminal data flows: PTY stdout -> WebSocket -> xterm.js (and reverse for input)
6. When `app.session_logging.enabled` is true, the same PTY output is streamed to a protected, per-launch transcript under `WEBMUX_HOME/logs/sessions/`
7. Session metadata and layout are persisted under `WEBMUX_HOME`; audit events are appended as JSONL

Desktop sessions follow the same REST-managed lifecycle, but their interactive streams use protocol-specific WebSocket handlers. VNC traffic is proxied directly; RDP traffic is translated through `guacd`. Agent sessions are internal terminal sessions created only after the requested tmux target passes access and existence checks.

## Event feed

`GET /api/events` is an authenticated Server-Sent Events stream of transient session lifecycle observations for headless clients and CLIs. It uses the same bearer authentication and owner scoping as `GET /api/sessions` (an account only ever receives events for its own, non-agent sessions). It is built on the `Broker` (`internal/session/events.go`); nothing is persisted. Coordination message notices are included and carry no message text (see below).

Envelope (the SSE `data:` line; `id:` is `<epoch>:<seq>`, `event:` is the type):

```json
{"seq":12,"epoch":"9f3c1a7b2d4e6a80","type":"session.connected","time":"2026-01-02T03:04:05.678Z","session_id":"...","data":{"state":"connected"}}
```

Types: `session.created` (`state`), `session.connected`, `session.exited` (`exit_code`; process ended, state `disconnected`), `session.disconnected` (`reason`; state forced to disconnected without a process exit, e.g. revocation), `session.deleted`, `program.status_changed` (`cleared:true`, or `state`, `kind`, `progress`, `app`, `stale`, `records`, `updated_at`; title and message text are omitted, refetch `GET /api/sessions`), `viewer.joined` / `viewer.left` (`viewer_id`, `viewer_count`), `coordination.message` (`record_id`, `state`, `kind`; a message was admitted to the session's inbox) and `coordination.receipt` (`record_id`, `state`; the recipient advanced delivered/acknowledged/completed), plus the control event `stream.resync`. Terminal output is never included.

Query: `after=<seq>` (resume), `epoch=<epoch>`, `types=a,b` (exact name, or prefix when it ends in `.`, e.g. `session.`), `session=<id>`. `Last-Event-ID` (`<epoch>:<seq>` or bare `<seq>`) is honoured when `after` is absent. Without `after`, the stream is live-only. Keepalive comments (`: keepalive`) are sent every 20 s.

`stream.resync` (`data.reason`: `epoch_changed`, `after_too_old`, `after_ahead`, `slow_consumer`, `closed`) tells the client that continuity is lost: refetch `GET /api/sessions`, then reconnect. For the first three reasons the stream stays open and the envelope `seq` is the owner's current head, so the client may keep reading; for `slow_consumer` and `closed` the server then ends the stream and `seq` is 0 (reconnect without `after`).

Semantics: `seq` is strictly increasing and gap-free per owner within an epoch (per owner, not per server, so one account cannot infer another's activity from gaps; filtered streams see gaps by design). `epoch` is random per process start; a new epoch invalidates all earlier sequence numbers. Live delivery is at-most-once and best-effort; there is no exactly-once delivery and no ordering across servers. Each owner retains the last 1024 events in memory for resume. Each subscriber has a 256-event queue; a consumer that falls behind is disconnected with `slow_consumer` and never blocks the broker. Limits: 8 concurrent streams per owner, 256 total (HTTP 429 beyond that).

### Owner messages to a session

`POST /api/session-coordination/messages` lets an authenticated account (an external agent, script or `webmux session send`) leave a durable message in the inbox of one of its own sessions. Body: `{request_id, kind: message|handoff, text, target: <member ref>}`; the target `ref` comes from `GET /api/session-coordination`. The ledger records the sender as the synthetic `owner-api` member, so the recipient sees it in `webmux coordinate view` (or MCP) and advances receipt state with the existing `delivered` / `acknowledge` / `complete` actions. Nothing is written to the terminal. `request_id` makes retries idempotent; reusing it with different content is HTTP 400. The target must be a present session on this server owned by the caller (otherwise `recipient-unavailable`); it needs no project binding, because an owner message is addressed by (host, session), and a recipient without one still sees it and can advance its receipt; other accounts' sessions are refused. Text is limited to 8192 bytes. Cross-server delivery is unchanged and still uses the federation coordination endpoints; a message admitted from a connected server also publishes `coordination.message` on the receiving owner's feed (a replayed admit may repeat it; dedupe by `record_id`). A target whose `node` is another server is forwarded to that peer over its HTTPS `coordination_messages` grant (`POST /api/federation/coordination/owner-messages`, pinned node identity and TLS key like the other federation endpoints). The peer records it from this server's `owner-api` identity (its node and account), so the same `request_id` from two origins never collides, and the recipient reads it from its inbox as for a local send. Delivery is synchronous and idempotent: HTTP 502 means the outcome is unknown, so retry with the same `request_id`. A peer without the grant yields `recipient-unavailable`. Nothing is written to the terminal, and there is no project or snapshot involved; the address is (host, session).

## Configuration

Runtime configuration is YAML under `WEBMUX_HOME/config/`, which defaults to `~/.config/webmux/config/`. Files in `webmux/config.defaults/` are templates copied on first run, not live configuration. Operators can edit allowlisted runtime-safe fields through `SettingsDialog` and `PUT /api/config`; the backend requires an administrator in secure mode and permits the operator in trusted mode. Startup-sensitive and security-sensitive fields remain file-managed. See the main README for formats and deployment details.

## Connected servers

File-managed `servers.yaml` defines outbound origins and inbound credentials
mapped to a single local session owner. Federation endpoints expose the terminal
session contract without exposing configuration, SSH keys or account APIs.
Controllers proxy HTTP operations and bridge terminal WebSockets on demand;
local credentials and peer credentials remain separate. Session IDs are paired
with a directory server ID in the combined viewer. Each server continues to own
its providers and durable metadata. See [server federation](server-federation.md)
for setup, revocation, messaging semantics and validation.
