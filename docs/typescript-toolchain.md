# TypeScript build and lint toolchains

Source builds use TypeScript 7's native compiler. Both the emitted terminal
helpers and the frontend build invoke `webmux/scripts/run-typescript.mts`;
strict source-inventory checks select the same compiler. The build compiles the
pinned `microsoft/typescript-go` module in `tools/typescript/go.mod` with Go
1.27.4, and identifies the result as `7.0.2+webmux.1`. The upstream compiler
source is unchanged; the build uses the fixed Go runtime and `x/text` 0.41.0.
Upstream's `noembed` build mode retains real standard-library paths for source
inventory checks. Library declarations, LICENSE and NOTICE.txt come from the
same checksum-verified source module, beside the generated executable in
`.build/typescript`. No prebuilt compiler executable is installed from npm.
See [the artifact audit](validation/typescript-native-948-2026-12-04/README.md).

ESLint still needs the JavaScript compiler API. The `typescript` dependency is
therefore an alias for Microsoft's `@typescript/typescript6` compatibility
package, within the parser's supported TypeScript 6.0 range. The separate source-built
compiler supplies TypeScript 7. This follows Microsoft's
[side-by-side migration guidance](https://devblogs.microsoft.com/typescript/announcing-typescript-7-0/#running-side-by-side-with-typescript-6-0).
No peer dependency bypass is used. Build scripts explicitly select the native
compiler rather than relying on npm's executable-link ordering.
Dependency identity checks bind explicit npm aliases to their declaring graph,
canonical package names and locked versions; unrelated renames remain refused.

Use the existing `make test lint` and `make build` entry points. All five strict
projects and the tracked/untracked source-coverage inventory remain required;
no project, source, assertion or lint rule is excluded for this migration.
Compiler discovery controls retain inherited configuration, excluded and loose
sources, ignored generated files and strict-option refusal, and exercise a real
native type error before correcting it.

Node's source-build minimum and private bootstrap remain unchanged. Installed
Go-only servers and clients do not acquire a Node or TypeScript dependency.
The compiler module and dependency checksums are locked build inputs. CI scans
the actual native compiler executable in addition to npm and application Go
audits. Full native platform checks and the broader #91/#816 provenance/release
gates remain required.
Refs #264 and #816.

Compiler preparation uses the normal build/workflow budget. Each project
configuration and source-inventory command retains its60-second limit, and
native compiler controls retain their existing workflow deadline. Go's build
cache avoids repeated compilation without substituting a downloaded executable.

Compiler bundles use immutable directories keyed by the complete executable,
library and notice contents beneath `.build/typescript`. Repeated/concurrent
preparation validates an existing complete bundle without replacing read-only
Windows files or a compiler in use; damaged cached contents remain errors.
