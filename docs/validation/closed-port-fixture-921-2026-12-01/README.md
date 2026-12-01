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
