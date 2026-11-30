"""Archive validation fixtures are not runnable native qualification evidence."""

import hashlib
import io
import json
from pathlib import Path
import tarfile
import tempfile
import unittest

from verify_linux_arm64_archives import verify


class LinuxARM64Archives(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix="webmux-arm64-archives-")
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        for component in ["all", "server", "client"]:
            self.bundle(component)

    def bundle(self, component, *, machine=183, manifest_patch=None, omit=None,
               extra=None, duplicate=False, elf_class=2):
        prefix = "webmux" if component == "all" else f"webmux-{component}"
        root = f"{prefix}-1.2.3-linux-arm64-native"
        archive = self.root / f"{root}.tar.gz"
        manifest = {"version": "1.2.3", "backend": "go", "component": component,
                    "platform": "linux", "arch": "arm64", **(manifest_patch or {})}
        programs = ["webmux", "webmux-client"] if component == "all" else [
            "webmux" if component == "server" else "webmux-client"]
        with tarfile.open(archive, "w:gz") as bundle:
            def add(name, data):
                info = tarfile.TarInfo(name)
                info.size = len(data)
                bundle.addfile(info, io.BytesIO(data))
            add(f"{root}/bundle.json", json.dumps(manifest).encode())
            for program in programs:
                if program == omit:
                    continue
                header = bytearray(64)
                header[:7] = b"\x7fELF\x02\x01\x01"
                header[4] = elf_class
                header[18:20] = machine.to_bytes(2, "little")
                add(f"{root}/bin/{program}", header)
                if duplicate:
                    add(f"{root}/bin/{program}", header)
            if extra:
                add(extra, b"unexpected")
        checksum = archive.with_name(archive.name + ".sha256")
        checksum.write_text(hashlib.sha256(archive.read_bytes()).hexdigest() + f"  {archive.name}\n")
        return archive

    def test_complete_arm64_set_passes(self):
        verify(self.root, "1.2.3")

    def test_each_wrong_architecture_with_valid_checksum_is_refused(self):
        for component in ["all", "server", "client"]:
            with self.subTest(component=component):
                self.bundle(component, machine=62)
                with self.assertRaisesRegex(ValueError, "not a Linux ARM64 ELF"):
                    verify(self.root, "1.2.3")
                self.bundle(component)
        self.bundle("client", elf_class=1)
        with self.assertRaisesRegex(ValueError, "not a Linux ARM64 ELF"):
            verify(self.root, "1.2.3")

    def test_manifest_mismatch_is_refused(self):
        for patch in [{"arch": "x64"}, {"version": "1.2.2"}, {"platform": "darwin"},
                      {"component": "client"}, {"backend": "node"}]:
            with self.subTest(patch=patch):
                self.bundle("server", manifest_patch=patch)
                with self.assertRaisesRegex(ValueError, "target/version mismatch"):
                    verify(self.root, "1.2.3")

    def test_missing_executable_and_unsafe_or_duplicate_paths_are_refused(self):
        self.bundle("server", omit="webmux")
        with self.assertRaisesRegex(ValueError, "missing native executable"):
            verify(self.root, "1.2.3")
        for patch in [{"extra": "../escape"}, {"duplicate": True}]:
            self.bundle("server", **patch)
            with self.assertRaisesRegex(ValueError, "unsafe or duplicate"):
                verify(self.root, "1.2.3")

    def test_checksum_and_missing_archive_are_refused(self):
        archive = self.bundle("server")
        archive.write_bytes(b"changed after upload")
        with self.assertRaisesRegex(ValueError, "checksum mismatch"):
            verify(self.root, "1.2.3")
        archive.unlink()
        with self.assertRaises(FileNotFoundError):
            verify(self.root, "1.2.3")


if __name__ == "__main__":
    unittest.main()
