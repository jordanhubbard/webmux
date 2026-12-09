# Common saved connection access

Status: implemented read-only source candidate; not deployed or wired into the phone UI.

Expose saved connection and credential-reference metadata through the general
/session-access/v1 runtime contract, independently of Omni:
GET /runtimes/{runtime}/connections and /connections/{id}, with equivalent
one-hop /peers/{peer}/runtimes/{runtime}/connections routes. These are fixed
read-only routes requiring explicit connection.list scope and exact runtime
audiences on both hops. Existing terminal, legacy saved-connection and server
grants acquire no new common capability implicitly.

The API returns catalog_revision and at most 100 connections plus 100 credential_refs per page. A single sealed cursor advances both collections and rejects changed catalogs. Every credential reference has its own credential-kind resource selection; connection and credential selections cannot be substituted for one another.

A general cooperating-resource/v1 selection retains authority/epoch, host,
runtime/incarnation, authority-qualified owner, resource kind/id/incarnation,
revision and expiry. This complements the existing session selection format;
it does not rename a connection into a session or change existing wire fields.
The same resource selection convention can cover other native resources later.

WebMux's implementation projects its existing saved-host/key catalog. Connections
carry only configured endpoint metadata, a native credential reference, an exact
resource selection and unknown reachability. Credential references contain only
ID, kind, label, algorithm and whether the stored metadata marks encryption.
The catalog does not open private key files, export passwords, passphrases,
private paths or secret values, or establish SSH connectivity or authentication.

A bounded generic Store.ReadConfigSnapshot reads and decodes related fixed-name
files under one configuration lock. Its opaque version changes on observed
physical/content replacement and every in-process write to a tracked file,
including an edit followed by restoration to the same content. Observed read failures also advance enrolled file versions, preventing restoration of an old selection after an unavailable file returns. Connection
selections bind this version through native HMAC identities. Store restarts are
separately fenced by runtime incarnation. No filesystem watcher or polling is
introduced, and a fully unobserved external in-place edit/restoration cannot be
claimed detectable. Key-file contents are not part of a metadata observation.

Provider and peer reads revalidate enrolled identities and capabilities before
and after bounded fixed-origin HTTP reads. Project only known fields and report
unknown reachability; reject malformed, ambiguous, cross-owner, replaced, stale
or disconnected observations.

General connection opening remains required after this read foundation. It must
use explicit connection.open consent, exact resource/credential selection,
fresh owner/metadata checks at launch, and original durable operation receipts
without automatic POST replay. This increment does not advertise or implement
that mutation. Existing separately authorized legacy saved-SSH use remains
available during source development.

Qualification covers resource wire ambiguity and expiry, atomic/bounded config
snapshots, ABA writes, local/provider/peer catalog projection, both-hop scope
checks, owner/runtime replacement, revocation in flight, duplicate identities,
private-field redaction and absence of key-file reads or session creation.
Native fleet/phone interaction remains a separate release gate.


## Verification and remaining delivery

- The complete WebMux Go race suite passes: 1,646 passed, zero failed and
  32 gated skips. The run includes storage, protocol, all HTTP APIs and other
  server packages; source remained stable.
- Focused race qualification passes 49 tests, including 21 shared descriptor
  cases, eight wire cases and their parent checks, owner/runtime/credential
  identity rejection, bounded paging, both-hop scopes, observed unavailability,
  metadata ABA, and concurrent peers with identical resource names.
- The existing actual Node bridge/voice client was rerun through two WebMux
  handlers to MAC's actual FastAPI application, an issued/revocable native
  registry credential and an isolated PostgreSQL AgentBus. A lost controller
  reply is recovered by a fresh Node process through GET of the original receipt.
  Exactly two distinct logical operations produce two streams/chunks; no extra
  POST is sent for recovery. The credential is revoked and owned fixture server
  and database stop afterward.
- That native integration qualifies existing session message/receipt and
  terminal composition at this production source, including the bridge's v2
  operation journal. It does not qualify a native MAC connection provider
  (MAC does not advertise this new optional capability), SSH authentication,
  worker consumption, power-loss durability, live fleet rollout or phone use.

The normative resource schema and 29-case shared corpus live in docs/protocol.
The initial Go implementation is qualified; adoption of these new resource
selectors and catalog reads in the Node/Python/Swift consumers remains work.
General connection.open admission/receipts and actual three-host credential use
also remain required for the broader integration goal. No secret-export or
control permission was added by this read-only increment.


## Node consumer interoperability

A subsequent opt-in owned Node/Go contract fixture exercises the actual bridge
client, foreground portal and voice broker through a WebMux controller, two
isolated receiving peer handlers and a generic HTTP connection provider. The
complete Go race run including that fixture passes 1,647 tests with zero failures
and 32 gated skips. Metadata reads preserve distinct native hosts for identical
resource names, exact connection/credential selections and safe projection;
only GET requests occur and no terminal is created. The matching bridge scope
passes 658 focused tests. This is isolated source interoperability, not native
MAC connection support, live fleet/phone acceptance or SSH authentication.

The subsequent [native original-admission foundation](common-connection-opening.md)
reserves durable creation identities before launching. General connection.open
HTTP/provider/peer routing, explicit client consent and actual SSH authentication
remain unfinished; no common opening capability is advertised yet.
