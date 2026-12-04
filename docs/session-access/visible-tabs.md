# Exact receiving-window session views

Issue #902 extends the common session contract with
`cooperating-presentation/v1`. Its effect is one additional visible view tab of
an **existing** WebMux terminal session in a specifically enrolled browser
document. It does not create a WebMux session, SSH connection, coding conversation,
or terminal input. Saved-connection `connection.open` and runtime attachment
retain their existing meanings and receipts.

This implementation is a browser consumer on the WebMux runtime. Native/phone
consumers and the MAC/Omni adapters must advertise their own support and preserve
their existing foreground, review and input boundaries before using this effect.
It does not qualify those consumers, recovery #895, cluster takeover, or release
readiness.

## Enroll and grant

An authenticated administrator explicitly selects **Enable view requests in this
window**. Enrollment is document-local, expires without polling, and is lost on
reload. Copy its displayed window ID into an explicit incoming session-client
grant using the existing owner-authenticated grant API. Enrollment alone grants
no agent permission. Existing grants gain no view permission.

For example, PUT `/api/server-grants/<grant-id>` with a fresh credential and:

```json
{
  "owner": "<existing administrator account>",
  "kind": "session-client",
  "credential": "<new private credential>",
  "scopes": ["view.list", "view.open", "operation.read"],
  "runtimes": ["webmux"],
  "expires_at": "<RFC3339 expiry>",
  "presentation": {
    "mode": "reviewed",
    "windows": ["<enrolled window id>"],
    "sessions": ["<existing native session id>"],
    "expires_at": "<RFC3339 expiry no later than grant expiry>",
    "max_views": 8,
    "per_minute": 4
  }
}
```

All six presentation policy fields are mandatory. Allowlist entries are exact,
not patterns. `max_views` is a bounded lifetime admission budget (1–100);
`per_minute` is bounded to 1–60. There is no automatic eviction or budget reset
that would allow an original request to run again.

`reviewed` requires approval in the chosen browser. **Unattended operation needs
an explicitly configured grant with `mode: "automation"`**, including the same
exact window/session allowlists, expiry and budgets. This is a new scoped
permission; it never follows from terminal, connection, fleet or session access.
Automation mode bypasses only this browser's extra review. It cannot waive the
requesting application's phone/native privileged-action review or grants.

## Request and original receipt

Using that credential, GET
`/session-access/v1/runtimes/webmux/windows` returns only the allowlisted fresh
window resource selections and existing session selections. It never returns
the private window proof. Copy the **entire** selections into:

```json
{
  "contract": "cooperating-presentation/v1",
  "request_id": "<stable original id>",
  "operation": "view.open",
  "intent": "additional-tab",
  "target": {"...": "entire cooperating-session selection"},
  "window": {"...": "entire cooperating-resource window selection"}
}
```

POST it to
`/session-access/v1/runtimes/webmux/windows/<window-id>/views`.
No arbitrary URL, command, terminal input or provider options are accepted.

A successful admission returns 202 with its original view ID and `review` or
`queued` phase. Neither means a tab is visible. Read
`/session-access/v1/runtimes/webmux/operations/<request-id>?kind=view.open`
for the original receipt. The chosen visible browser consumes at most one claim,
mounts a separate tab and joins the exact original native session generation.
Only after its terminal has joined and its active panel has rendered while the
document is visible does the browser acknowledge `rendered`.

An expired original is a durable no-effect decision recorded under the same journal lock as claim consumption. Receipt formatting never infers terminal expiry from the wall clock of an old snapshot; a concurrently consumed original retains its claimed or rendered outcome.

A repeated identical request returns the same original identity. Reusing its
request ID with changed target/window/body fails. A crash or lost response after
claim is `uncertain`; neither another browser nor a restart silently inserts a
replacement tab. A lost positive render acknowledgment can settle the original
receipt using the original document's private proof, including after a server
restart. That acknowledgment has no new UI effect.

New effects recheck the current owner, grant, audience, policy, epoch, host,
runtime, session generation and document incarnation. Closing/reloading a
window, changing a grant, deleting/replacing the session, or expired selections
fail closed. The owner may manually show or close an already-created view.
Closing it detaches its viewer and preserves the original session and provider.

## Durable state and qualification

The separate private presentation journal uses cross-process locking, atomic
replacement and an authoritative marker outside its data directory. Missing,
malformed, over-capacity or conflicting authoritative state fails closed.
Claim consumption survives server process restart. This journal does not consume
or broaden the existing saved-connection operation store.

Tests cover strict parsing, current authority, review, scoped automation,
wrong-window and wrong-proof rejection, concurrent duplicates, preserved
uncertainty, original acknowledgment, journal loss and view-only UI behavior.
The browser qualification uses real browser pages and the production broker with
one private fixture provider; its evidence distinguishes visible rendering from
synthetic HTTP acknowledgments. It is not fleet/provider restart qualification.


## Owned saved-connection composition qualification

`TestSavedConnectionOriginalPresentedInExactNativeBrowser` combines the existing
production `connection.open` SSH fixture with real receiving-browser review and
presentation of that exact admitted session. It keeps the connection and view
credentials separate, rejects scope inheritance and a substituted session, checks
actual Chromium launch arguments, and requires the original view on duplicate
requests. It observes one chosen additional tab and zero in the other window.
A complete benign owner-authorized input control first proves the owned SSH
peer's byte counter; subsequent presentation must change neither that counter nor
the SSH authentication/shell counts. This peer discards input and cannot execute
arbitrary commands. No installed SSH trust or application grant is changed.

The view is qualified while the original SSH provider is connected. The later
planned application restart separately verifies the original connection receipt
without creating another SSH shell. An admitted historical connection receipt
alone does not establish a currently connected provider, and presentation must
not implicitly reconnect it.

This opt-in Unix native test needs both private, mode-0600 manifests:

- `OMNI_COMMON_SSH_FIXTURE_FILE`: the existing `owned_fixture`, `webmux_binary`,
  `webmux_sha256`, and `source_root` fields. Here `source_root` is the matching
  application's `<checkout>/webmux` directory; build that checkout first.
- `WEBMUX_SAVED_PRESENTATION_FIXTURE_FILE`: `owned_fixture: true`, absolute
  `node_binary` and `browser_binary` paths, and their lowercase SHA256 values in
  `node_sha256` and `browser_sha256`. The selected Chromium must actually launch
  with its sandbox enabled. No weaker browser is substituted.

Use the repository's pinned Go/Node toolchains and Makefile cache locations when
running the named Go test with `-race`. Missing explicit native fixture admission
is reported as a skip, not native acceptance. The substantive run must show the
named test passing with zero skips, matched source/binary identity and the bounded
browser evidence. Keep manifests, generated credentials and raw native artifacts
private. This is Unix SSH/presentation evidence; phone/App Attest, other platforms,
shared-daemon recovery, MAC/OpenShell profile and fleet acceptance remain separate.
