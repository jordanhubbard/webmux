# Destination reservation and routing qualification

Issue [#1049](https://github.com/jordanhubbard/webmux/issues/1049), following
`c44188137ce7a84e156b50160d45157385a085e2`. This extends the existing source,
continuation and accepted-result work. Production migration is approved, but
this branch is not deployed and authenticated cross-host migration is unfinished.
No additional universal release gates are introduced.

## Retained behavior

The receiver reserves the original conversation before importing its history.
A private durable record pins source authority/task/fence, verified source-stop
receipt, capsule/accounting/policy digests and receiver-allocated launch paths.
It excludes an existing owned claim and prevents ordinary registration from
bypassing the reservation. Corrupt records fail closed, including in terminal
mode and when querying another owner's routing exclusions.

| Receiver state | Ordinary native access | Mutation permit |
| --- | --- | --- |
| reserved | Hidden | One preparation attempt may be retained |
| prepare-pending | Hidden | No second preparation permit |
| prepared | Hidden; actual claim and original-task alias retained atomically | Await source custody transfer |
| start-pending | Hidden | Exact source authorization retained once before native activation |
| active | Exact owned peer only | Requires source-authority running confirmation |
| closed | Hidden | Cannot reopen on a delayed running snapshot |

The session catalog excludes reserved IDs from inventory/list/loaded/activity,
including shared disk history. Previously retained steering/resume closures
recheck reservation revision at dispatch. Pending reviews, transcript/task reads
and messages cannot bypass the fence. Routing projections reveal no private
launch paths, source evidence or foreign owner identity. The native continuation
resolves to the unchanged original task ID/Spec and remote authority; it does not
mint a destination-local task, authority or steering lease.

Managed profile **version 3** must precede destination admission. Earlier strict
readers refuse that version; current readers reject a downgraded profile while
reservations exist. Ordinary managed workers retain version-2 compatibility when
there are no destination reservations. Stop older live servers before admission:
a file contract cannot revoke already-connected clients.

The controller-only Linux enrollment checks the live qualified native peer and
exact paused goal, then commits claim/continuation/original-task mirror together.
These ledger operations are not public HTTP/model JSON proof endpoints. Their
caller still needs authenticated peer transport and migration policy.

## Evidence

`TestOfficialContinuationUsesDurableDestinationJournal` passed on Meateater in
4.27 seconds using the checksum-pinned official Codex 0.174.0 binary and a local
deterministic provider. It used two distinct supervised execution services and
**separate source and receiver ledgers on ONE physical host**. It reserved before
history import, restored original partial history/objective/remaining budget
paused, retained source custody authorization before native activation, restarted
the receiver after discarding the start acknowledgement and refused another
permit. Source-authority running confirmation published exact owned input.
Actual native tools wrote and checked the result, completed the original goal,
sealed/stopped the destination and passed pre-pinned independent validation.
The receiver then retired input and mirrored the single accepted original result.
The paired JSON/log files bind executable and output digests. This is not a
multi-host transport or production-session qualification.

Focused HTTP routing/profile tests also passed as a native Linux AMD64 test
binary on Meateater (fake native endpoints; no inference). Development-host
race tests passed for destination journal, managed routing and profile behavior;
the full coordination race suite passed in 53.368 seconds, followed by focused
race coverage of the final additional source-identity checks. Linux vet passed
for coordination and HTTP; Windows AMD64 coordination test cross-compilation
passed. No production credentials or existing user work were used in fixtures.

## Remaining integration

Authenticated pinned-authority checkpoint/command transport and its production
controller must invoke reservation before import, retain native start permission
before dispatch and reconcile uncertain preparation/start without replay. Source
terminal retirement and recovery must prevent reopening old source work; managed
activity hints must reach the evaluator. Linked-worktree transfer and persistent
migration policy/UI/API/evaluator activation remain. The required acceptance is
still an actual already-running multi-host job with transfer/admission/start and
controller-restart failures, followed by review, merge, release and all-five-host
rollout. These fixtures do not establish that acceptance or a fleet speedup.
