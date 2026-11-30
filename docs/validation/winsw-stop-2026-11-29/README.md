# WinSW custom-account stop candidate (#832)

Original Packaging run46321655327, job141530918135, source68e93927 fails
installed MSI/service qualification under the real custom service account.
The LocalSystem sequence passes. During custom-account terminal/transcript stop,
WinSW2.12.0 records its native child exiting0, then throws NullReferenceException
through `Process.GetProcessTimes`/`StartTime`, `GetChildren` and `DoStop`; SCM still
reports Running and the original stop assertion fails. The original outcome is
retained in [the excerpt](original-stop-failure.log). No unchanged rerun, stop
error suppression, deadline/assertion change or policy bypass is made.

[Upstream WinSW #1544](https://github.com/winsw/winsw/pull/1544) removes disposal
from the process-exit callback because the stop thread can still use that same
Process object. Its released source is
`bd2ec76b57cd0fbad9244b3e12e836789ddca570`, tag2.14.2.
The [candidate receipt](candidate.json) records the old and new asset hashes.
The official `WinSW.NET462.exe` bytes match the release API SHA256; the installer
keeps mandatory hash verification and now uses the .NET4.6.2 artifact. The
Windows setup guide states that prerequisite. This is an upstream fix matching
the observed process-lifetime failure, pending native qualification of WebMux's
unchanged original service and MSI targets.

No native Windows result is claimed from Linux asset/source inspection. Required
checks include LocalSystem and custom-account install, reconfigure/rollback,
terminal child exit, complete acknowledged transcript drain, stop/start,
uninstall and MSI upgrade on supported native targets. The previous #572
missing-deadline/runner failure remains a distinct unattributed event.

Changing the download pin applies to new service installation; it does not
replace a wrapper already running or retained under ProgramData. Existing
installed-wrapper migration, with original SCM account/configuration custody,
remains required under #832/#816. Do not close those issues from this candidate
or treat a fresh-install pass as installed-upgrade acceptance. Operator services
and existing Windows installations were not changed.

## Installed wrapper migration candidate

The follow-up adds a stopped-only migration to `reconfigure`: recognize only
the previously shipped2.12.0 hash, refuse a running/unknown legacy wrapper,
download/hash-verify2.14.2 before mutation, recheck stopped state and old bytes,
then replace the executable with a private rollback copy while updating the
runtime XML. SCM registration/account and installed environment stay in place.
A failed XML update restores the old wrapper; a failed rollback retains its
backup for recovery. A stopped service remains stopped. Normal2.14.2
reconfiguration keeps its existing running-service behavior.

New native controls inject a legacy-hash observation against a real running
fixture and require its original PID/account/XML/health to survive refusal.
They then place the actual digest-verified2.12.0 asset in the stopped service,
require unknown-byte refusal and rollback after a real read-only XML failure,
then migrate the stopped old wrapper and legacy launch XML, retain account/home
and environment, and explicitly start/health-check/uninstall. The actual old
wrapper is not executed by the stopped-file migration control. Original
transcript/child-exit assertions and deadlines remain intact.

Both PowerShell sources parse with the official portable PowerShell7.7.0 on
Linux, whose downloaded archive matches its release API SHA256. Service-render
controls pass. This is syntax/template inspection, not a native Windows result.
The new SCM, file-replacement, refusal and rollback controls await native
Windows qualification before this follow-up can close #832. The first pin-only
#833 candidate has a separate passing Windows AMD64 package run; it does not
qualify these additional migration controls.
