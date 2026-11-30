"""Inspect downloaded Linux ARM64 bundles without extracting or running them."""

import argparse
import hashlib
import json
from pathlib import Path, PurePosixPath
import re
import tarfile


def verify(directory: Path, version: str) -> None:
    if not re.fullmatch(r"\d+\.\d+\.\d+(?:-[\w.-]+)?", version):
        raise ValueError("invalid native version")
    for component, programs in {
        "all": {"webmux", "webmux-client"},
        "server": {"webmux"},
        "client": {"webmux-client"},
    }.items():
        prefix = "webmux" if component == "all" else f"webmux-{component}"
        root = f"{prefix}-{version}-linux-arm64-native"
        archive = directory / f"{root}.tar.gz"
        with archive.open("rb") as source:
            hasher = hashlib.sha256()
            for block in iter(lambda: source.read(1024 * 1024), b""):
                hasher.update(block)
            digest = hasher.hexdigest()
        checksum = archive.with_name(archive.name + ".sha256")
        if checksum.read_text().strip() != f"{digest}  {archive.name}":
            raise ValueError(f"checksum mismatch: {archive.name}")
        seen, binaries = set(), set()
        manifest = None
        total = 0
        with tarfile.open(archive, "r:gz") as bundle:
            for member in bundle:
                path = PurePosixPath(member.name)
                if (path.is_absolute() or ".." in path.parts or not path.parts
                        or path.parts[0] != root or path in seen
                        or not (member.isfile() or member.isdir()) or member.mode & 0o6000):
                    raise ValueError(f"unsafe or duplicate archive entry: {member.name}")
                seen.add(path)
                total += member.size
                if len(seen) > 256 or member.size < 0 or total > 512 * 1024 * 1024:
                    raise ValueError("native archive exceeds inspection bounds")
                if member.name == f"{root}/bundle.json":
                    if not member.isfile() or member.size > 4096:
                        raise ValueError("invalid bundle manifest")
                    with bundle.extractfile(member) as source:
                        manifest = json.load(source)
                if path.parent == PurePosixPath(root, "bin"):
                    if not member.isfile() or path.name not in programs or member.size < 64:
                        raise ValueError(f"unexpected native executable: {member.name}")
                    with bundle.extractfile(member) as source:
                        header = source.read(64)
                    # ELF64, little endian, current identification, AArch64.
                    if (header[:7] != b"\x7fELF\x02\x01\x01"
                            or int.from_bytes(header[18:20], "little") != 183):
                        raise ValueError(f"not a Linux ARM64 ELF executable: {member.name}")
                    binaries.add(path.name)
        expected = {"version": version, "backend": "go", "component": component,
                    "platform": "linux", "arch": "arm64"}
        if not isinstance(manifest, dict) or any(manifest.get(k) != v for k, v in expected.items()):
            raise ValueError(f"bundle target/version mismatch: {archive.name}")
        if binaries != programs:
            raise ValueError(f"missing native executable: {archive.name}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    args = parser.parse_args()
    metadata = Path(__file__).resolve().parents[1] / "webmux/package.json"
    try:
        verify(args.directory, json.loads(metadata.read_text())["version"])
    except (OSError, ValueError, tarfile.TarError) as error:
        parser.exit(1, f"Linux ARM64 archive verification failed: {error}\n")
    print("Linux ARM64 archive checksums, manifests and ELF architectures verified.")
