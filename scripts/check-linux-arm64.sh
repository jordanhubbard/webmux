#!/bin/sh
# Native-runner admission, before any ARM64 build or qualification claim.
set -eu

require_equal() {
  if [ "$1" != "$2" ]; then
    printf 'Linux ARM64 admission: %s is %s; expected %s\n' "$3" "$1" "$2" >&2
    exit 1
  fi
}

kernel=$(uname -s)
require_equal "$kernel" Linux kernel
kernel_arch=$(uname -m)
require_equal "$kernel_arch" aarch64 kernel-architecture
node_platform=$(node -p process.platform)
require_equal "$node_platform" linux node-platform
node_arch=$(node -p process.arch)
require_equal "$node_arch" arm64 node-architecture
go_os=$(go env GOOS)
require_equal "$go_os" linux go-target-os
go_arch=$(go env GOARCH)
require_equal "$go_arch" arm64 go-target-architecture
go_host_arch=$(go env GOHOSTARCH)
require_equal "$go_host_arch" arm64 go-host-architecture
printf 'Native Linux ARM64 kernel, Node and Go host/target admission passed.\n'
