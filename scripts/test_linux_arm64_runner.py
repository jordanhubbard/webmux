"""Exercise the real admission shell with isolated command responses.

These controls prove refusal logic, not the architecture of the test host.
The hosted ARM64 jobs run the same shell against their actual tools/kernel.
"""

import os
from pathlib import Path
import subprocess
import tempfile
import unittest


SCRIPT = Path(__file__).with_name("check-linux-arm64.sh")


@unittest.skipIf(os.name == "nt", "POSIX runner admission")
class LinuxARM64Admission(unittest.TestCase):
    def run_admission(self, **overrides):
        with tempfile.TemporaryDirectory(prefix="webmux-arm64-admission-") as root:
            commands = {
                "uname": """case "$1" in
  -s) printf '%s\\n' "$MOCK_KERNEL" ;;
  -m) printf '%s\\n' "$MOCK_KERNEL_ARCH" ;;
  *) exit 64 ;;
esac
""",
                "node": """[ "$1" = -p ] || exit 64
case "$2" in
  process.platform) printf '%s\\n' "$MOCK_NODE_OS" ;;
  process.arch) printf '%s\\n' "$MOCK_NODE_ARCH" ;;
  *) exit 64 ;;
esac
""",
                "go": """[ "$1" = env ] || exit 64
case "$2" in
  GOOS) printf '%s\\n' "$MOCK_GO_OS" ;;
  GOARCH) printf '%s\\n' "$MOCK_GO_ARCH" ;;
  GOHOSTARCH) printf '%s\\n' "$MOCK_GO_HOST_ARCH" ;;
  *) exit 64 ;;
esac
exit "${MOCK_GO_EXIT:-0}"
""",
            }
            for name, body in commands.items():
                command = Path(root, name)
                command.write_text("#!/bin/sh\nset -eu\n" + body)
                command.chmod(0o700)
            return subprocess.run(
                ["/bin/sh", str(SCRIPT)],
                env={
                    "PATH": root,
                    "MOCK_KERNEL": "Linux",
                    "MOCK_KERNEL_ARCH": "aarch64",
                    "MOCK_NODE_OS": "linux",
                    "MOCK_NODE_ARCH": "arm64",
                    "MOCK_GO_OS": "linux",
                    "MOCK_GO_ARCH": "arm64",
                    "MOCK_GO_HOST_ARCH": "arm64",
                    **overrides,
                },
                capture_output=True,
                text=True,
                timeout=5,
                check=False,
            )

    def test_consistent_native_environment_is_admitted(self):
        result = self.run_admission()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("admission passed", result.stdout)

    def test_each_foreign_identity_is_refused(self):
        for key, value, witness in [
            ("MOCK_KERNEL", "Darwin", "kernel"),
            ("MOCK_KERNEL_ARCH", "x86_64", "kernel-architecture"),
            ("MOCK_NODE_OS", "darwin", "node-platform"),
            ("MOCK_NODE_ARCH", "x64", "node-architecture"),
            ("MOCK_GO_OS", "windows", "go-target-os"),
            ("MOCK_GO_ARCH", "amd64", "go-target-architecture"),
            ("MOCK_GO_HOST_ARCH", "amd64", "go-host-architecture"),
        ]:
            with self.subTest(key=key):
                result = self.run_admission(**{key: value})
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(witness, result.stderr)
                self.assertNotIn("admission passed", result.stdout)

    def test_failed_go_identity_probe_is_not_admitted(self):
        # Valid-looking stdout must not hide the tool's failing exit status.
        result = self.run_admission(MOCK_GO_EXIT="19")
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn("admission passed", result.stdout)


if __name__ == "__main__":
    unittest.main()
