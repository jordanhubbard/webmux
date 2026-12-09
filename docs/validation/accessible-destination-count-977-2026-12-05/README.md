# Accessible destination count: first failure and observation boundary

Issue [#977](https://github.com/jordanhubbard/webmux/issues/977) adds source140 to
the #816 inventory. Every preceding139 criterion object, non-issue inventory
field and all16 ordered gates remain unchanged.

Exact main `231be9019c8cab15d800b50baf6486495e1f34fe` failed the original
[Windows browser target](https://github.com/jordanhubbard/webmux/actions/runs/47497472286/job/145603708743):
`browser-accessible-actions.spec.ts:199` expected `linkDocuments`2, received3.
The counter includes page-initiated navigation and subsequent accessible-link
activation. Three HTTP arrivals do not establish three dispatched actions.
The original job remains failed; downstream reconnect/visual steps were skipped.

Retained first-failure custody is private under
`/mnt/extra/webmux-validation/816-resume-20261204/pr976-main231be901-windows-browser-first-failure`:

- Complete job log SHA256
  `09c01a334c4c76fd3b2242ca9bf9a1b501b5a8502197741b365badafda72e4fb`.
- Original browser artifact15923564305, 39,515,345 bytes, valid ZIP CRC, SHA256
  `debf84163abdd5b4bc9eafb01c4cf13acfe96fb14ee1d16bc57d4e7553ac195a`.
  Its metadata binds run47497472286 and main231be901; its error context confirms
  the original exact2/actual3 failure. A first download observation timed out;
  rereading the artifact did not rerun CI.

The page's asynchronous100ms route poll has no navigation latch. This is a
hypothesis, not an established cause. Native Chrome controls with no WebMux
actions did not reproduce multiple destination requests: a three-request barrier
first timed out with only one route request; a delayed complete route response
and a separate headers-flushed/three-body release each produced one destination
request. The controls, unsuccessful assertions and timeouts remain retained.
These observations do not justify a latch repair or establish a Windows cause.

The diagnostic change records only the first eight destination arrivals' current test
phase, HTTP method and the three fixed `Sec-Fetch` navigation fields. The final
assertion includes those observations in its failure message. Arrival phase does
not prove request initiation phase. No arbitrary headers, credentials or browser
profile contents are recorded. No additional network request, wait, retry,
deadline, production mutation or dispatch is added.

The original90-second deadline, final exact2 assertion, all one-dispatch,
stale-document/element, foreign-viewer, privacy, dialog, iframe and focus checks
remain. Closed #776/#828 concerned an earlier fresh-read identity failure and do
not explain this count mismatch. Original native causal acceptance, any justified
repair, complete applicable/current-source/main checks and all140 source
requirements/16 ordered release gates remain open.

Local validation of the diagnostic patch passes all five strict TypeScript
projects and the original focused accessible-actions test with actual sandboxed
Google Chrome158.0.8127.88 on Linux AMD64. Initial direct invocations stopped
before checking/running tests because the host-default Go cache was root-owned;
using the existing repository-owned Make caches corrected that invocation
precondition without changing permissions or test limits. The local pass does
not explain the retained Windows failure or establish native Windows acceptance.
An independent comparison confirms all original assertion expressions/deadlines
(apart from the added failure message), timer lines and action/HTTP invocations
remain identical. Current-source full CI, integration and exact-main remain
required.
