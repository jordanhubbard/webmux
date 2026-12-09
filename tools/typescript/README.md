# Native TypeScript build module

This independent build-only module pins Microsoft's TypeScript 7 compiler
source and the corrected text dependency. `webmux/scripts/native-typescript.mts`
builds it with the pinned Go 1.27.4 toolchain using read-only module resolution,
without a workspace override or user Go build flags. It copies upstream library
declarations and licenses from that same verified module into `.build/typescript`.
The application server module is separate.

Use `make test lint` or `make build`. Direct npm source-build commands also need
a Go launcher. The native build selects the pinned toolchain through Go, which
uses an available matching toolchain or downloads and verifies it. Installed Go-only
applications do not install this compiler. See `docs/typescript-toolchain.md`
and the retained #948 artifact comparison for scope and outstanding admission.
