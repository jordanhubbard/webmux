"""Exercise cold-tool selection and refusal paths without network downloads."""
from pathlib import Path
import os
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class BootstrapTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="webmux-bootstrap-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.bin = self.root / "bin"
        self.bin.mkdir()
        self.cache = self.root / "toolchains"
        self.mod = self.root / "go.mod"
        self.mod.write_text("module fixture\n\ngo 1.27.5\n")
        self.env = dict(os.environ, PATH=str(self.bin) + os.pathsep + os.environ["PATH"])
        # A failed/corrupt download is enough to prove missing tools reach provisioning,
        # and that unverified bytes never become an executable installation.
        self.executable("curl", 'echo "$*" > "$PROBE_URL"\nwhile [ "$#" -gt 0 ]; do\n'
                        'if [ "$1" = --output ]; then shift; printf corrupt > "$1"; fi\nshift\ndone\n')
        self.env["PROBE_URL"] = str(self.root / "download")
        self.executable("uname", 'case "$1" in -s) echo Linux ;; -m) echo x86_64 ;; esac\n')
        self.executable("npm", "exit 0\n")

    def executable(self, name, body):
        p = self.bin / name
        p.write_text("#!/bin/sh\n" + body)
        p.chmod(0o755)
        return str(p)

    def run_tool(self, tool, command=None):
        return subprocess.run(["sh", str(ROOT / "scripts/bootstrap-toolchain.sh"), tool,
                               command or tool, str(self.cache), str(self.mod)],
                              env=self.env, capture_output=True, text=True, timeout=10)

    def test_compatible_tools_need_no_cache_or_download(self):
        self.executable("node", "echo v24.22.3\n")
        self.executable("go", "echo 'go version go1.27.5 linux/amd64'\n")
        for tool in ["node", "go"]:
            with self.subTest(tool=tool):
                r = self.run_tool(tool)
                self.assertEqual(r.returncode, 0, r.stderr)
        self.assertFalse(self.cache.exists())
        self.assertFalse((self.root / "download").exists())

    def test_old_node_and_missing_go_download_but_reject_corrupt_archives(self):
        self.executable("node", "echo v22.22.1\n")
        self.executable("go", "exit 127\n")
        for tool, archive in [("node", "node-v24.22.3-linux-x64.tar.gz"),
                              ("go", "go1.27.5.linux-amd64.tar.gz")]:
            with self.subTest(tool=tool):
                r = self.run_tool(tool)
                self.assertNotEqual(r.returncode, 0)
                self.assertIn("Checksum mismatch", r.stderr)
                self.assertIn(archive, (self.root / "download").read_text())
                self.assertEqual(list(self.cache.iterdir()), [], "Partial install or lock leaked")

    def test_missing_node_is_provisioned(self):
        self.executable("node", "exit 127\n")
        r = self.run_tool("node")
        self.assertIn("Installing node", r.stderr)
        self.assertIn("Checksum mismatch", r.stderr)

    def test_newer_node_uses_qualified_major_instead(self):
        self.executable("node", "echo v26.8.1\n")
        r = self.run_tool("node")
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("Installing node 24.", r.stderr)
        self.assertIn("Checksum mismatch", r.stderr)
        self.assertIn("node-v24.22.3-", (self.root / "download").read_text())

    def test_explicit_incompatible_override_is_not_replaced(self):
        command = self.executable("custom-node", "echo v22.22.1\n")
        r = self.run_tool("node", command)
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("Explicit node override", r.stderr)
        self.assertFalse(self.cache.exists())
        self.assertFalse((self.root / "download").exists())

    def test_explicit_node24_below_jsdom_floor_is_refused(self):
        for version in ["24.0.0", "24.14.99"]:
            with self.subTest(version=version):
                command = self.executable("custom-node", f"echo v{version}\n")
                r = self.run_tool("node", command)
                self.assertNotEqual(r.returncode, 0, "Unsupported minor was admitted")
                self.assertIn("24.15.0", r.stderr)
                self.assertFalse(self.cache.exists())
                self.assertFalse((self.root / "download").exists())

    def test_node24_build_floor_is_accepted_without_download(self):
        for version in ["24.15.0", "24.15.1", "24.22.3"]:
            with self.subTest(version=version):
                self.executable("node", f"echo v{version}\n")
                r = self.run_tool("node")
                self.assertEqual(r.returncode, 0, r.stderr)
                self.assertFalse(self.cache.exists())
                self.assertFalse((self.root / "download").exists())

    def test_default_below_floor_node24_selects_pinned_toolchain(self):
        self.executable("node", "echo v24.14.99\n")
        r = self.run_tool("node")
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("Checksum mismatch", r.stderr)
        self.assertIn("node-v24.22.3-", (self.root / "download").read_text())
        self.assertEqual(list(self.cache.iterdir()), [])

    def test_go_pin_cannot_silently_lag_module_requirement(self):
        self.mod.write_text("module fixture\n\ngo 1.28.0\n")
        self.executable("go", "echo 'go version go1.27.5 linux/amd64'\n")
        r = self.run_tool("go")
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("Update the pinned Go bootstrap", r.stderr)
        self.assertFalse((self.root / "download").exists())

    def test_make_build_uses_both_toolchains_and_locked_install(self):
        r = subprocess.run(["make", "--no-print-directory", "-n", "-j4", "build"],
                           cwd=ROOT, capture_output=True, text=True, timeout=10)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout.count("bootstrap-toolchain.sh go"), 1)
        self.assertEqual(r.stdout.count("bootstrap-toolchain.sh node"), 1)
        self.assertIn("npm ci --workspace=frontend --include-workspace-root", r.stdout)
        self.assertNotIn("npm install", r.stdout)

    def test_make_ignores_older_bootstrapped_go(self):
        server = self.root / "webmux" / "server"
        server.mkdir(parents=True)
        (server / "go.mod").write_text(self.mod.read_text())
        (self.root / "scripts").symlink_to(ROOT / "scripts", target_is_directory=True)

        legacy = self.root / ".build" / "toolchains" / "go" / "bin"
        legacy.mkdir(parents=True)
        old_go = legacy / "go"
        old_go.write_text("#!/bin/sh\necho 'go version go1.27.4 linux/amd64'\n")
        old_go.chmod(0o755)
        self.executable("go", "echo 'go version go1.27.5 linux/amd64'\n")

        result = subprocess.run(["make", "-f", str(ROOT / "Makefile"), "toolchain-go"],
                                cwd=self.root, env=self.env, capture_output=True,
                                text=True, timeout=10)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse((self.root / "download").exists())
        self.assertTrue(old_go.is_file())

    def test_make_defaults_to_private_caches_and_honors_overrides(self):
        fixture = self.root / "cache.mk"
        fixture.write_text(f"include {ROOT / 'Makefile'}\nprobe-caches:\n"
                           "\t@printf '%s\\n' \"$$GOMODCACHE\" \"$$GOCACHE\" \"$$PLAYWRIGHT_BROWSERS_PATH\"\n")
        env = dict(os.environ)
        for key in ["GOMODCACHE", "GOCACHE", "PLAYWRIGHT_BROWSERS_PATH"]:
            env.pop(key, None)
        for override in [False, True]:
            with self.subTest(override=override):
                if override:
                    env.update(GOMODCACHE="/chosen/module cache", GOCACHE="/chosen/build cache",
                               PLAYWRIGHT_BROWSERS_PATH="/chosen/browser cache")
                r = subprocess.run(["make", "--no-print-directory", "-f", str(fixture), "probe-caches"],
                                   cwd=ROOT, env=env, capture_output=True, text=True, timeout=10)
                self.assertEqual(r.returncode, 0, r.stderr)
                expected = [env["GOMODCACHE"], env["GOCACHE"], env["PLAYWRIGHT_BROWSERS_PATH"]] if override else [
                    str(ROOT / ".build/go-mod"), str(ROOT / ".build/go-cache"), str(ROOT / ".build/playwright")]
                self.assertEqual(r.stdout.splitlines(), expected)


if __name__ == "__main__":
    unittest.main()
