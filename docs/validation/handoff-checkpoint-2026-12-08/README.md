# Existing-task checkpoint data qualification

The #1049 checkpoint package seals the selected native rollout, a separate
original-goal/accounting record, and the entire supported workspace. It does
not launch a destination or constitute a completed migration.

Capture includes staged Git index state, unstaged changes, ignored/untracked
files, non-Git directories, empty directories, file modes and modification
times. Three inventory/hash passes refuse additions, removals or changed files.
The caller must retain task authority and the frozen source execution domain
through capture. `Domain.CheckFrozen` reads the pinned kernel event descriptor
without a service-manager RPC or a control-file write between checkpoint files.

Archives bind original task/owner/native incarnation/scope and conversation.
The explicit accounting record retains original objective, token/time usage and
remaining original budget across continuation generations. Generation identity
does not assume increasing wall-clock timestamps: two native goals can have
identical second-resolution creation times. Exhausted budgets stay exhausted.
Only the selected conversation is read from the native home; account credentials
and unrelated conversations are excluded. Workspace content is private task
data and may itself contain secrets; it must use the authorized transfer path.

Import is bounded, private, hash-verified and non-overwriting. It rejects changed
scope/accounting, truncated or trailing data, traversal, duplicate entries, links
and unsupported file types. Before any execution, readiness can be reconciled
from a sealed manifest after a lost prepare reply. Changed files, permissions,
timestamps, unexpected metadata files, replaced directory roots and revoked task
authority invalidate that readiness. It is not a source-stop/start/completion
permit, and cannot reset a workspace after execution may have begun.

Focused race tests pass on macOS. The same checkpoint tests pass on Linux AMD64
(Madmax) and ARM64 (Sparky); the updated real-kernel freeze/readback/stop test
passes on Madmax. Windows cross-compilation and focused vet pass. `receipt.json`
records source and test evidence hashes. These are opt-in change qualifications,
not additional universal release gates. No production session was migrated.

## Remaining limitations

Linked Git worktrees and external Git object alternates are currently refused;
their portable export still needs implementation. Symlinks, hardlinks, special
files and privileged modes are also refused. ACLs, extended attributes, numeric
ownership and running process state are not portable checkpoint contents.
Default bounds are 256 MiB total, 64 MiB per file and 16,384 entries. Larger
supported bounds require explicit caller configuration.

The controller still needs managed registration/routing, typed source pause,
durable independent stop reconciliation, destination native context installation
and goal continuation, original task completion, migration policy/UI/API and
actual multi-host failure/restart acceptance. Production approval is recorded;
activation follows that qualification. These data primitives remain dormant.
