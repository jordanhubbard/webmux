# Discovery qualifier socket ownership (#964)

The unmodified native two-host lifecycle command fails on clean `22307edc`.
Seven checks pass, including discovery, direct TLS, explicit browser enrollment,
port migration, controller restart, departure/expiry and identity-preserving
rejoin. Its final policy-disable check sees disabled policy and no candidates,
then fails the original zero-owned-UDP assertion with four sockets. The original
failure, source, binary hashes, log and successful cleanup remain retained in
the [receipt](receipt.json). This is not an eight-check native pass.

Node discovery and the receive-only MAC browser start independently. A matched
actual-binary controls on native Linux AMD64 and ARM64 measure the same counts:

| Node browsing | MAC selection | Owned UDP sockets |
| --- | --- | ---: |
| Disabled | Default independent browser | 4 |
| Disabled | Explicit absent owned worker config | 0 |
| Enabled | Default independent browser | 6 |
| Enabled | Explicit absent owned worker config | 2 |

The supported explicit worker-config path fails closed when that private file
is absent. It does not browse, inspect a real worker credential or enroll a
worker. Node browsing still owns its two scoped IPv4 sockets in that mode.
All eight owned control processes stop. The AMD64 control uses the original
receiver artifact; the ARM64 control uses the original controller artifact.
Each architecture keeps identical binary bytes across its four controls.

The qualifier now selects a nonexistent path inside each owned process's fresh
private home, refuses an existing entry and verifies the controller's explicit
`configuration_invalid` / `discovered=false` state. Normal product behavior is
unchanged. Original lifecycle assertions, final socket inspection and observation
deadlines remain; no MAC bypass flag or authority implementation is added.

The first corrected run at `4aecd647` passes explicit MAC isolation and the first
three native checks, then fails the unchanged 20-second background port-migration
predicate. Its failure, source identity and complete cleanup are retained under
[#965](https://github.com/jordanhubbard/webmux/issues/965); a later passing run
would not explain it. Bounded failure-only directory/candidate/native TLS
observations now run after that predicate fails and always rethrow its original
error. These observations cannot pass or extend the migration gate.

A separate [controlled refresh observation](../discovery-refresh-boundary-965-2026-12-05/README.md)
shifts the receiver restart to immediately after a fresh service response while
retaining that original migration predicate and deadline. Its native result
remains pending; it does not replace the original failed command.

The complete original lifecycle command passes all eight checks at `4669d984`,
including policy disablement with zero controller UDP sockets. All three MAC
isolation observations show the explicit unavailable state; source identity,
clean before/after state and all cleanup checks pass. The qualifier bytes are
unchanged by this evidence update. That later pass does not explain #965's
original timeout. Separate merged main `d5200e30` passes complete `make test lint`
with unchanged HEAD and clean source; it does not contain this fixture correction.

Full updated fixture-branch Make/current-head checks, review and actual-main
integration remain pending. #964 adds source 135; #965 adds source
136, preserving every preceding criterion object and all 16 ordered gates. Original #631/#664/#816
requirements, including broader platform, IPv6-only/scoped-link-local, forged-node,
real-agent/MAC, recovery, consumer and release acceptance, remain open. Installed
services, profiles, accounts, network policy and user sessions are unchanged.
