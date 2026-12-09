PR validation belongs to the current candidate. An older success does not
qualify changed source. CI, Packaging and native Windows ARM64 qualification are
the publication workflows. A release promotes the admitted main Packaging
artifacts without rebuilding the platform matrix; see the complete [release gate inventory](../../docs/release-gates.md).

Investigation workflows are explicitly dispatched tools, not automatic PR/push
checks or universal publication requirements. Keep ordinary regression coverage
in the existing platform suites. Do not add repeated full test passes when the
same behavior and environment are already covered.

CI, Packaging and native Windows ARM64 PR updates supersede obsolete ordinary
runs within the same PR/workflow. Explicit reruns, main pushes and manual
dispatches retain independent groups. Never interpret a cancelled old run as a
passing current candidate.
