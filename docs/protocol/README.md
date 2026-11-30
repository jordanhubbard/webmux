# Selection conformance

Canonical wire fields are defined by `cooperating-sessions-selection-v1.schema.json`.
The Go implementation is `webmux/server/internal/sessionprotocol`; the Node
consumer in Codex iOS is `host/fleet-session-contract.mjs`. Both execute the same
`cooperating-sessions-selection-v1.json` vectors.

These are descriptor and freshness checks, not an authentication mechanism.
The current runtime adapter must derive its descriptor from native state after
revalidating the authenticated principal and grants. A caller cannot mint
authority by constructing a matching JSON object. Provider integration is pending.

Wire decoders must reject extra or duplicate fields, invalid UTF-8 and unsafe
numbers before constructing a descriptor. Do not use a permissive parser and
infer that these object-level checks recovered a discarded duplicate key.
Selections contain only bounded ASCII opaque IDs and an integer Unix millisecond
deadline, encoded as decimal digits without exponent or fraction notation;
do not put display names, paths, tokens or native transcripts in them.
The authority qualifies every principal; matching user names do not link accounts.
Display metadata and credential references remain separate from selection identity.

The initial corpus covers unchanged identity, independent changes to each
identity component, cross-authority ownership, incarnation/revision changes,
expiry and deadline renewal, invalid IDs, overflow and fractional timestamps.
The Node tests also reject proxies/accessors, inherited fields and extra keys.
Runtime adapters must additionally test their actual authorization, revocation,
native selection and dispatch boundaries; passing this corpus does not establish
remote session access or physical phone acceptance.
