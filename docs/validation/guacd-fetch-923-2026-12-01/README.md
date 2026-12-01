# Pinned guacd release fetch route

Original `37a573e4` Linux ARM64 job142499014469/run46606061655 fails before the
qualified RDP proxy build. Its retained artifact15466923538 contains three curl
connection timeouts to archive.apache.org:443 with zero archive bytes received.
Original job/build logs and the 18,423,750-byte ZIP are retained privately; ZIP
CRC and member checks pass. The [failure admission](original-failure.json)
records hashes, exact limits and the evidence boundary. The original runner's
route/firewall/server cause is not established.

The builder now uses the [source download route published by Apache](https://guacamole.apache.org/releases/1.6.0/)
for the same Guacamole1.6.0 archive. The detached signature stays on the main
ASF downloads site, separately from the archive's mirror-selection query.
KEYS remains on the ASF downloads site. Version, pinned SHA256 and signer
fingerprint are unchanged, as are curl's two retries, 15-second connection,
120-second transfer and 400-second wrapper bounds. All GPG, extraction,
compiler, dependency, RDP and job assertions/inventories remain unchanged.
[ASF distribution documentation](https://infra.apache.org/release-publishing.html)
describes its current downloads/CDN and historical archive roles.

Actual acquisition through the corrected official route retrieves 1,252,749
bytes with the original SHA256 and validates the detached signature against
the original release signer. Full builder-entry controls model an exhausted
original-route exit28 and reach extraction after verified new-route acquisition.
They separately reject a modified archive before GPG/build, an invalid signature
through real GPG, and a mismatched expected signer before extraction. Public
release files are used; private test keyrings isolate GPG from user state. No
compiler or installer runs in these controls, and no original bound is enlarged.
The controlled old transport models the retained exhausted failure; it does not
prove why the original remote connection was unavailable.

Local FreeRDP2 development headers are absent, so these are acquisition/trust
controls, not a local native guacd/RDP build admission. Complete corrected native
AMD64/ARM64 CI and RDP workflows, current-source checks, review/integration and
full #923/#816 acceptance remain required. Original #915 and #922 findings are
distinct. Every previous source and release gate is retained; #921 remains the
verified component. No unchanged failed CI rerun is requested.
