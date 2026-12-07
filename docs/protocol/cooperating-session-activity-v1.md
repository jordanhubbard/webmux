# Authorized native activity subscriptions

Tracking: [WebMux #995](https://github.com/jordanhubbard/webmux/issues/995), [Omni Codex #35](https://github.com/jordanhubbard/codex-ios/issues/35).

The cooperating-sessions/v1 contract optionally advertises `session.activity` on the explicitly enrolled Codex adapter. It reuses the existing daemon catalog, owner authorization and bounded owner event broker. No separate direct Codex integration is required to consume this capability.

`GET /session-access/v1/runtimes/codex/activity` and the equivalent `/session-access/v1/peers/{peer}/runtimes/codex/activity` require session.read, the codex audience, the configured owner and, for peers, the current X-Peer-Selection. Account or terminal JWTs do not replace the scoped credential.

A first read returns a fresh snapshot. Continue with its opaque `cursor` for a bounded 18-second subscription, allowing a 25-second client deadline. Native notifications wake observation; a two-second reconciliation interval covers native providers that omit hints. The bridge can subscribe independently of phone status queries. Calls only list loaded IDs, read metadata and read goal status; they do not resume, send, approve or mutate goals.

The page includes contract, runtime identity, sessions (at most32), coverage, observed_at_ms, cursor, reset and events (at most64). Each row includes a fresh native selection, native_status, waiting flags, goal_known and nullable goal `{status,created_at}`. Objective text and native notification bodies are not published. Unknown/system-error candidates remain distinct from idle and make coverage partial. An empty complete snapshot means no visible loaded sessions within this configured daemon scope; a failed observation is an HTTP error, never an empty complete result. Historical session inventory remains independent and may omit a loaded conversation.

Events contain only sequence, epoch and `native.activity.changed`. They invalidate state; they are not historical session identity or goal-state records. The authoritative snapshot is sampled after acknowledged invalidations and fenced against current grant/profile, endpoint identity and reservation revision before publication. Native hints and intermediate states may coalesce. This interface does not guarantee archival delivery of a short-lived state that has resolved before an authorized observation.

On reset, changed incarnation or reconnect, replace current rows using the fresh snapshot. Do not replay native actions. Existing broker epoch/ring/queue/subscription limits apply in an isolated owner namespace; ordinary account event subscriptions do not receive native activity. Malformed, ahead, stale and wrong-epoch cursors require rejection or reset. Private/reserved sessions cannot reappear through retained event payloads.

Consumers must distinguish goal status `blocked` (and usage/budget limits) from host loss. A failed host read leaves last-known state as historical and current state unknown; it does not assert a goal block. Consumers should persist bounded notice/episode identities in installation and authority-scoped private storage, discard caches on enrollment changes, and reconcile after reconnect. This API does not deliver APNs notifications or wake a suspended phone.

Qualification must include a blocked native fixture followed through an already-open subscription, disconnected endpoint, reservation changes, unknown coverage, cursor resync and peer contract validation. Native simulator and production-host acceptance remain separate from synthetic fixtures.
