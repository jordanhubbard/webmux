# Homebrew native component attribution

Refs [#91](https://github.com/jordanhubbard/webmux/issues/91).

The collector previously supplied Debian attribution only, leaving installed
Homebrew tools without package/license-document evidence. It now resolves the
selected Cellar, requires the exact installed formula/version, and keeps current
formula license metadata separate from the installed keg's hashed SPDX document.
This is attribution and distributor evidence, not legal approval or an audit.

Sixteen controls pass on native Darwin ARM64 and Linux ARM64, with no skips.
They cover existing process/file/ownership boundaries plus exact installed-version
selection, Cellar/symlink escapes, malformed/truncated/failed/wrong metadata,
foreign/oversized SBOM files, duplicate SPDX identity refusal, and independent
source/bottle declarations. Focused Python semantic lint passes.

Native collector observations verify the installed tmux/Mosh source and bottle
declarations on Puck and Mosh client/server declarations on Natasha. The Linux
Mosh wrapper's metadata query remains unavailable; later client/server success
does not attribute that initial result. System/custom tools keep their existing
unsupported or Debian state. Explicit audit paths are not described as service
PATH observations. All output files are private and earlier observations remain.

The first real SBOM positive control refused two matching package names. Source
inspection showed the legitimate source-archive and bottle entries have distinct
SPDX identities. The corrected reader preserves both records and their separate
versions/licenses, and a duplicate-ID refusal control guards ambiguity. The
original refused output remains retained. A separate explicit SSH selection
failed because that Homebrew executable was absent; no Homebrew SSH result is
claimed. Existing system SSH version/file evidence is independent.

[The receipt](receipt.json) pins both qualified Python files and every private
native observation, including original refusals. No service was restarted,
software installed/upgraded, real credential read, native provider activated,
or legal agreement accepted. Full #91 security/deployment/license and WiX
eligibility acceptance remains open.
