# Retained APT source-selection controls (#950)

## Completed retained-control evidence

Merged main `b8b306deeca471957a21e149cc914cea4e13eefb` preserves all nine
original test ASTs/assertions and passes all12 controls. The reviewed head's22
applicable hosted checks pass (only optional attachment skips); its calculated
merge tree matches actual main. Both complete unchanged native Ubuntu22.04/24.04
APT workflows pass again on that exact main through the existing manual trigger.
[Completed source/job/report evidence](completed-admission.json) records the
signed selected-update, controlled429/zero selected requests, untrusted-key
refusal and original source/configuration preservation. The three isolated
negative mutations remain retained. No helper, qualifier, trust, retry, deadline
or original workflow was changed. Earlier pending statements below retain their
initial checkpoint scope. Broader487/816 and all16 release gates remain required.

The old branch's test blob `6aa4899157b33198a6cd7ebd62023afcce57cca9`
contains explicit stale-format and vendor-only/duplicate-URI controls that the
current suite no longer directly exercises. Main6737d354's nine current controls
pass; that result does not prove the older regression intent was retained.

Restore real-filesystem legacy-to-Deb822 and reverse transitions, checking stale
selected formats are empty, selected suites/keys remain correct, original
configuration is unchanged and repeated preparation is idempotent. Restore actual
configuration-entry refusal of vendor-only and duplicate-URI input before private
output. Preserve disabled source metadata without activation, and verify explicit
fixture enablement retains mixed/commented URI isolation, ports architecture,
suites/types/components and the full inline key body. The current serializer's
separator space after an empty Signed-By field is expected explicitly; the key
body and original source bytes remain exact.

All nine existing test method ASTs and assertions are unchanged. The helper,
qualifier and workflow implementation are unchanged. All12 tests pass locally.
Three isolated fixture mutants fail the restored assertions: retain stale legacy
selection, retain stale modern selection, and activate disabled sources. The
mutants never touch system APT, trust stores, network or installed packages.
[local-controls.json](local-controls.json) retains scope and log hashes. An initial
new-fixture header-spacing mismatch and its exact correction are separately
retained in private host logs.

The unchanged native Ubuntu22.04/24.04 APT workflow must still pass its complete
signed selected update, original controlled unrelated-feed failure/zero selected
requests and untrusted-key refusal, with existing retries/timeouts/deadlines.
Current-source/review/main integration remains pending. This is regression-control
reconciliation, not proof of a new production APT failure or release acceptance.
The ledger retains all128 baseline objects, preserves main's identical948 row
and adds950 as the130th retained source. All16 #816 release
gates and original #487 requirements remain required.

After PR947 integration, main `df77fb77` is composed into this candidate. The
sole conflict is the shared948 ledger insertion; all129 main objects/non-issue
metadata are preserved exactly and950 remains the additional130th row. APT test,
helper, qualifier and workflow bytes are identical to the native-qualified
`fcc2c9d9` checkpoint above; fresh combined-head checks remain required.
