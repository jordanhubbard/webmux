# TypeScript build and lint toolchains

Source builds use TypeScript 7's native compiler. Both the emitted terminal
helpers and the frontend build invoke `webmux/scripts/run-typescript.mts`;
strict source-inventory checks select the same compiler. The runner resolves
its declared executable through the public `@typescript/native/package.json`
metadata, because the package does not export its `bin/tsc` subpath.

ESLint still needs the JavaScript compiler API. The `typescript` dependency is
therefore an alias for Microsoft's `@typescript/typescript6` compatibility
package, within the parser's supported TypeScript 6.0 range. The separate
`@typescript/native` alias supplies TypeScript 7. This follows Microsoft's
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
Native compiler platform packages are locked build dependencies; full native
platform checks and the broader #91/#816 provenance/release gates remain required.
Refs #264 and #816.
