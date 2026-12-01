# Conversation-only recall after actual native recovery

Four installed Codex 0.172 Linux direct/no-daemon cases cover ordinary turns and
persistent goals, each with planned/crash host-cache loss, on production source
`27f4471f`. They preserve the first durable effect and actually continue after
cache loss. A later task also survives controller failure without a new native
execution or turn, then continues after provider loss and an unclean restart.

After both recoveries, a fresh prompt asks for a separate random value supplied
only in the original native user prompt. The value is unrelated to the on-disk
canary nonce, absent from project files and all earlier tool inputs/outputs,
and omitted from the recall request. Each native final answer and matching
completion contain exactly that value; the recall turn has no tool calls or
outputs. The same conversation and executable/version are retained. These
controls establish conversation recall within these installed-runtime cases;
they do not establish candidate-fork model/account/catalog or policy parity.

Each case then passes both completed-cache-loss idle startups with zero native
executions: eight starts total. Controller cleanup succeeds, and independently
checked recorded survivor process fingerprints are gone. Persistent goals
retain their identity and finish complete. Raw values, journals, IDs, caches,
snapshots, signatures, process identities, account state and traces stay private.

## Retained first goal-qualifier failure

The first planned-goal recall assay failed its new qualifier assertion. Native
goal-store completion preceded the enclosing native turn's final answer and
completion. The qualifier captured its journal boundary too early and consumed
that old completion as if it ended recall, before the new recall turn answered.
The original failed result/journal/log and successful cleanup remain retained.
This does not demonstrate a native recall or production recovery failure.

A replay of that retained journal confirms the corrected readiness control
rejects the original boundary, accepts the actual enclosing-turn completion,
and rejects the later active recall turn. The qualifier now waits for that
explicit enclosing-turn boundary before capturing its recall suffix. Original
recovery, exact-answer, no-tools, matching-turn and idle assertions and their
deadlines remain unchanged. Five validator tests cover prompt echoes, wrong
answers/turns, incomplete/duplicate turns, tool/unknown execution items and
this goal/turn boundary; CI now runs them. Ordinary cases retain their `7c96b3e3`
harness identity; corrected goal cases use `68ad8355`. Production/runtime bytes
remain the same throughout; no operator service is restarted or reconfigured.

All 124 indexed sources and 16 ordered gates remain open. Shared-daemon/native
selection, other providers/platforms, reboot/service/package/executable upgrades,
full recovery/persistence/concurrency/uncertainty/manual UI, native-fork and
account/provider/policy parity, authority, fleet/cluster and release acceptance
remain required. This evidence closes no issue or ordered gate.
