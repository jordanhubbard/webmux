# Closed-port fixture cross-family isolation (#921)

The original full Make run on `f3e6c26d` fails in the IPv6 recently-closed-listener
control: its chosen port 43443 remains globally unavailable. Immediate socket
inspection finds a live IPv4 WebMux listener and no IPv6 listener on that port.
The operator process has been alive about 18 hours and is left untouched. This
is an after-failure observation, without a before/during native socket trace.
The original log digest and exact source/tree are retained in the admission.

The original fixture's ephemeral IPv6 allocation does not establish the finder's
required global-availability precondition. An additional owned control binds an
IPv4 listener and supplies its port as the first IPv6 fixture candidate. The
original fixture completes its TCP/close sequence, then fails the same
`closed listener moved` assertion because the IPv4 listener is still live. The
production finder correctly refuses that port.

The fixture now checks a candidate globally before exercising the original
connection/close/TIME_WAIT sequence. Candidate selection is bounded at 20; an
occupied candidate is rejected before any test connection is created. The
selected port's final equality assertion runs once, with every original
connection, half-close, read and two-second deadline assertion retained. A
candidate that changes ownership before the fixture can bind still fails.
There is no port change after exercise, actual-assertion retry, delay increase,
IPv6 skip, production-probe relaxation or operator-service interference.

The controlled first candidate is rejected, a globally available fixture port
passes the original close sequence, and the still-live IPv4 owner continues to
refuse allocation and deliver its byte to its client. All five top-level finder
tests pass under the race detector, with no skips; vet passes. Production finder
bytes remain unchanged. Complete corrected Make and native Windows/macOS/Linux
current-source/review/integration acceptance remain pending. Original #839
public-runtime saved-port restart and #844 coordination timeout requirements
remain distinct and required through #816.

## Completed component audit on merged main

The pending Make/platform statements above describe the initial checkpoint.
The [completion admission](completion-admission.json) now verifies the original
#921 component criteria against current canonical main `8423dea8`, whose tree
exactly equals tested `8c309ca6`. The complete corrected Make passes: 1,416
browser cases, 415 frontend cases and 116 helper passes, retaining two helper
and 13 optional native integration skips. Original failing and corrected full
logs are retained and their digests were rechecked. The owned old-fixture
conflict control remains distinct from the unavailable before/during trace of
the original operator socket; that original observation is not overstated.

Complete native server targets pass on Linux AMD64/ARM64, macOS ARM64 and
Windows AMD64/ARM64, with exact checkout, native Go host/target and empty test
filter environment recorded. Each reports the finder package passing. The
finder source contains no skips; the Windows ARM64 JSON independently records
all five top-level finder tests and 14 subtests passing, with zero skips or
failures. Four targets run the original complete race suite; Windows ARM64
runs its original complete native JSON suite and vet. No inventory or bound
was changed to obtain these results.

Review confirms that the original connection/half-close/read/close/TIME_WAIT
body and final equality assertion are byte-identical after the pre-exercise
allocation change. Production finder bytes are unchanged. The fixture still
fails if ownership changes before binding, and never retries the exercised
assertion. PR #920 merged normally after 21 applicable checks passed; exact
merged-main CI, Packaging and native ARM64 workflows pass. No operator service
was stopped, signalled or reconfigured. This completes the #921 fixture
component. The existing closed #839 tracker is unchanged; #844 remains open.
Their original requirements remain distinct from this fixture repair, and all
16 #816 release gates remain open. The 124-source inventory is retained in full.
