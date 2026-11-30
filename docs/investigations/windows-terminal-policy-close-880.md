# Terminal policy-close ordering (#880)

The native Windows AMD64 unit job on source `861fc4ac` failed
`TestCommonTerminalStreamRechecksRoleAndGrantAfterAttach`: after revoking the
grant and sending forbidden input, the client received a TCP reset instead of
WebSocket close 1008. The original test, including its three-second deadline,
is unchanged by this candidate. The independent coordination timeout #844
remains open.

## Demonstrated defect and candidate

The original terminal handler sends a Close control frame and immediately
closes TCP. Its writer also closes TCP on return. A client can already queue
input after receiving HTTP 101, before the handler's post-upgrade authorization
check and before joining the terminal viewer.

`TestCommonTerminalRevocationDrainsClosingHandshake` holds the completed 101
write at the connection boundary, revokes the grant, and queues input before
allowing that check to proceed. Against unchanged production source `861fc4ac`,
this new test fails because transport closure precedes reading the peer's
closing handshake. It passes with the candidate. The observer does not inject
a Windows reset; this establishes a premature-close ordering defect, not yet
the cause of the original Windows transport result.

The terminal handler now sends Close once and keeps its existing sole reader
active for the peer's closing response. It discards subsequent application
frames and bounds the response with a one-second underlying connection read
deadline after the bounded Close write. The writer stops without immediately
closing TCP when a closing handshake is active. Initial rejection follows the
same bounded protocol before reader/writer startup. Other WebSocket routes
retain their existing close behavior.

[RFC 6455 section 1.4](https://www.rfc-editor.org/rfc/rfc6455.html#section-1.4)
describes how closing a socket with unread incoming data can produce a reset
and lose queued data, and why the WebSocket closing handshake matters. This
supports the candidate mechanism; native failure attribution still requires
runtime evidence.

## Verification and remaining acceptance

- The negative control uses unchanged production `861fc4ac` and fails at
  `transport closed before reading the peer's close handshake`; its complete
  raw log SHA256 is
  `fe5cea6c5219e629f7948644d1371321e0336288a276bfb1c2fa5c7849571c7a`.
  The observer and original added test body remain identical in the positive
  candidate.
- A controlled-process test observes valid input and actual output, revokes
  one grant, requires close 1008, and uses authorized input through a second
  unchanged grant as a FIFO barrier to prove forbidden input was not dispatched.
  That second grant continues streaming and the owned process remains alive.
- An unresponsive peer cannot retain the rejection handler indefinitely.
- The complete Linux server race suite passes: 1,720 test passes, 37 existing
  test skips, 40 package passes and three packages without tests. Raw log
  SHA256: `7fa44be1d23d64901ffe562b2e300fb2e436759ff4586ceec0085873197f881b`.
  The first full run caught an incorrect initial-state assumption in the new
  controlled-process fixture. That failure is retained; the fixture now checks
  `connecting` initially and `connected` after actual process output. No original
  assertion or production code was changed between those two full runs.
- `go vet ./...` passes. HTTP API tests compile for Windows AMD64 and ARM64;
  compilation does not qualify either Windows runtime.

Complete original Windows unit and retained/native terminal gates on the final
source, original-failure attribution, review, and canonical integration remain
required. No production service, profile, credential or native account was
changed for this investigation. This candidate does not close #880 or #816.
