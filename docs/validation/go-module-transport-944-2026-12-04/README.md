# Pinned module transport control (#944)

The original macOS ARM64 job failed fetching `golang.org/x/sys@v0.47.0`
for the retained Ultraviolet module. Its peer reset an HTTP/2 stream before
those package assertions could run. The original source/run/job and full-log
hash are retained in `admission.json`; the upstream proxy/route cause remains
unknown. A later successful download is not original failure attribution.

CI now prefetches the three maintained Go module graphs using HTTP/1.1 only
in download child processes. Existing proxy, TLS, SumDB, credentials and
other runtime settings remain intact. There is one shared 120-second fetch
budget, no retries, and byte-for-byte manifest checks. Original race/vet
commands, test inventories and the native job deadline are unchanged. Go's
cache key includes all three checksum files. No global Go setting changes.

The checked-in Linux fixture uses the actual Go downloader, the original
module checksum lines and an owned local TLS proxy. It reproduces the same
HTTP/2 reset; HTTP/1.1 then fetches the exact pinned artifact. A well-formed
archive with modified contents fails Go's checksum verification. Untrusted
certificates and permanent proxy authorization refusals also fail. Original
manifests remain unchanged. The fixture's CA is scoped to its own Go child
processes; nothing is installed into host trust. The certificate-environment
control is Linux-specific and does not qualify macOS or Windows trust stores.

After the normal prefetch has populated a disposable module cache, reproduce:

```sh
mkdir -p .build/go-module-944
# Replace the cache argument with the populated path from `go env GOMODCACHE`.
go run tests/fixtures/go-module-transport.go \
  --module-cache /absolute/populated/module-cache \
  --output-base .build/go-module-944
```

The Node helper suite additionally verifies scoped environment changes,
all module paths, the total budget, no retry after errors/timeouts and refusal
of changed manifests. Original failed and successful fixture attempts remain
separate in private host staging. This local control does not establish that
the corrected original macOS job passed. Native current-source/platform,
review/main integration and complete release requirements remain open.
