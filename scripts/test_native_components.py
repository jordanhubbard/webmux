import importlib.util
import io
import json
import os
from pathlib import Path
import tempfile
import subprocess
import sys
import unittest
from unittest.mock import Mock, patch

spec = importlib.util.spec_from_file_location("native_components", Path(__file__).with_name("native-components.py"))
inventory = importlib.util.module_from_spec(spec)
spec.loader.exec_module(inventory)


class NativeInventory(unittest.TestCase):
    @unittest.skipUnless(hasattr(os, "mkfifo") and hasattr(os, "O_NONBLOCK"), "POSIX named-pipe controls")
    def test_fifo_tool_and_mapped_file_reads_are_bounded(self):
        # Run the real blocking-open shapes in children. A regression cannot
        # hang this test runner, even when there is deliberately no FIFO writer.
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            fifo = root / "pipe"
            os.mkfifo(fifo, 0o600)
            (root / "package").mkdir()
            (root / "package" / "copyright").symlink_to(fifo)
            proc = root / "77"
            proc.mkdir()
            (proc / "exe").symlink_to(root / "guacd")
            info = fifo.stat()
            (proc / "maps").write_text(
                f"1000-2000 r-xp 0 {os.major(info.st_dev):x}:{os.minor(info.st_dev):x} {info.st_ino} {fifo}\n")
            script = '''import importlib.util, json, pathlib, sys
from unittest.mock import Mock, patch
spec = importlib.util.spec_from_file_location("inventory", sys.argv[1])
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)
root = pathlib.Path(sys.argv[2])
if sys.argv[3] == "tool":
    with patch("sys.argv", ["inventory", "--output", str(root / "result.json"), "--tool", "ssh=" + str(root / "pipe")]), patch.object(m.shutil, "which", return_value=None):
        m.main()
    result = json.loads((root / "result.json").read_text())["tools"]["ssh"]
    assert result["state"] == "unavailable" and "Not a regular file" in result["error"], result
    assert "versionProbe" not in result
elif sys.argv[3] == "mapped":
    with patch.object(m, "process_identity", return_value=("stable", 1, 2)):
        result = m.observe_guacd(77, Mock(), root)["mappedFiles"][0]
    assert result["state"] == "unavailable" and "Not a regular file" in result["error"], result
else:
    original = pathlib.Path
    with patch.object(m, "Path", side_effect=lambda value: root if value == "/usr/share/doc" else original(value)):
        result = m.copyright_evidence("package")
    assert result["state"] == "unavailable" and "Not a regular file" in result["error"], result
'''
            for mode in ("tool", "mapped", "copyright"):
                with self.subTest(mode=mode):
                    child = subprocess.run([sys.executable, "-c", script, str(Path(inventory.__file__).resolve()),
                                            str(root), mode], capture_output=True, text=True, timeout=3)
                    self.assertEqual(child.returncode, 0, child.stderr)

    @unittest.skipUnless(hasattr(os, "mkfifo") and hasattr(os, "O_NONBLOCK"), "POSIX replacement control")
    def test_regular_path_replaced_by_fifo_before_open_is_refused(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "tool"
            path.write_bytes(b"regular executable fixture")
            script = '''import importlib.util, os, pathlib, sys
from unittest.mock import patch
spec = importlib.util.spec_from_file_location("inventory", sys.argv[1])
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)
path = pathlib.Path(sys.argv[2])
original = os.open
def replace_and_open(target, flags, *args, **kwargs):
    path.unlink()
    os.mkfifo(path, 0o600)
    return original(target, flags, *args, **kwargs)
with patch.object(m.os, "open", side_effect=replace_and_open):
    try:
        m.file_identity(path)
    except ValueError as error:
        assert "Not a regular file" in str(error)
    else:
        raise AssertionError("A changed path supplied file identity")
'''
            child = subprocess.run([sys.executable, "-c", script, str(Path(inventory.__file__).resolve()), str(path)],
                                   capture_output=True, text=True, timeout=3)
            self.assertEqual(child.returncode, 0, child.stderr)

    def test_maps_deduplicate_segments_but_keep_deleted_identity(self):
        line = "1000-2000 r-xp 00000000 08:02 17 /tmp/libguac-client-rdp.so"
        data = inventory.parse_maps(line + "\n" + line.replace("r-xp", "r--p") + "\n" + line + " (deleted)\n"
                                    "3000-4000 rw-p 00000000 00:00 0 [heap]\n")
        self.assertEqual(len(data), 2)
        self.assertEqual({item["deleted"] for item in data}, {False, True})
        self.assertEqual({item["mappedInode"] for item in data}, {17})
        for text in ["broken", line.replace("08:02", "broken"), line.replace("rdp.so", r"rdp\012.so")]:
            with self.assertRaises(ValueError):
                inventory.parse_maps(text)

    @unittest.skipUnless(hasattr(os, "getuid"), "Linux process-file fixture uses POSIX ownership")
    def test_live_file_inode_must_match_and_deleted_files_are_not_rehashed(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            proc = root / "77"
            proc.mkdir()
            exe = root / "guacd"
            exe.write_bytes(b"\x7fELFfixture")
            (proc / "exe").symlink_to(exe)
            (proc / "stat").write_text("77 (guacd worker) " + " ".join(["S"] + ["0"] * 18 + ["123"]))
            info = exe.stat()
            row = f"1000-2000 r-xp 0 {os.major(info.st_dev):x}:{os.minor(info.st_dev):x} {info.st_ino} {exe}"
            (proc / "maps").write_text(row + "\n" + row.replace(str(exe), str(root / "deleted.so")) + " (deleted)\n")
            packages = Mock()
            packages.lookup.return_value = {"state": "unowned"}
            result = inventory.observe_guacd(77, packages, root)
            states = {Path(item["path"]).name: item["state"] for item in result["mappedFiles"]}
            self.assertEqual(states, {"guacd": "recorded", "deleted.so": "deleted"})
            packages.lookup.assert_called_once()
            (proc / "maps").write_text(row.replace(f" {info.st_ino} ", f" {info.st_ino + 1} "))
            result = inventory.observe_guacd(77, packages, root)
            self.assertEqual(result["mappedFiles"][0]["state"], "replaced_on_disk")
            self.assertNotIn("file", result["mappedFiles"][0])

    def test_reused_process_id_refuses_a_successful_observation(self):
        with tempfile.TemporaryDirectory() as directory:
            proc = Path(directory) / "77"
            proc.mkdir()
            (proc / "exe").symlink_to(Path(directory) / "guacd")
            (proc / "maps").write_text("1000-2000 rw-p 0 00:00 0 [heap]\n")
            with patch.object(inventory, "process_identity", side_effect=[("123", 1, 2), ("456", 1, 2)]):
                with self.assertRaisesRegex(RuntimeError, "identity changed"):
                    inventory.observe_guacd(77, Mock(), Path(directory))

    @unittest.skipUnless(hasattr(os, "getuid"), "POSIX process ownership fixture")
    def test_native_tool_process_binds_the_owned_executable_and_refuses_replacement(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            proc = root / "77"
            proc.mkdir()
            exe = root / "tmux"
            exe.write_bytes(b"\x7fELFfixture")
            (proc / "exe").symlink_to(exe)
            (proc / "stat").write_text("77 (tmux server) " + " ".join(["S"] + ["0"] * 18 + ["123"]))
            packages = Mock()
            packages.lookup.return_value = {"state": "recorded"}
            result = inventory.observe_native_tool("tmux", 77, packages, root)
            self.assertEqual((result["tool"], result["pid"], result["startTicks"]), ("tmux", 77, "123"))
            self.assertEqual(result["file"], inventory.file_identity(exe))
            packages.lookup.assert_called_once_with(exe.resolve())
            with self.assertRaisesRegex(ValueError, "must be a live ssh executable"):
                inventory.observe_native_tool("ssh", 77, packages, root)
            start, device, inode = inventory.process_identity(proc)
            with patch.object(inventory, "process_identity", return_value=(start, device, inode + 1)):
                with self.assertRaisesRegex(RuntimeError, "does not match"):
                    inventory.observe_native_tool("tmux", 77, packages, root)
            with patch.object(inventory, "process_identity",
                              side_effect=[(start, device, inode), ("456", device, inode)]):
                with self.assertRaisesRegex(RuntimeError, "identity changed"):
                    inventory.observe_native_tool("tmux", 77, packages, root)

    @unittest.skipUnless(sys.platform == "linux", "Linux procfs executable fixture")
    def test_unlinked_live_executable_is_hashed_without_attributing_replacement(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            exe = root / "tmux"
            exe.write_bytes(Path("/bin/sh").read_bytes())
            exe.chmod(0o700)
            original = inventory.file_identity(exe)
            # Block in the shell's read builtin, keeping this exact process
            # alive without a child process or a timing-based wait.
            with subprocess.Popen(["sh", "-c", "read -r line"], executable=exe, stdin=subprocess.PIPE) as process:
                try:
                    exe.unlink()
                    exe.write_bytes(b"replacement at the original path")
                    packages = Mock()
                    result = inventory.observe_native_tool("tmux", process.pid, packages)
                    self.assertTrue(result["unlinked"])
                    self.assertEqual(result["formerPath"], str(exe))
                    self.assertEqual(result["file"]["path"], f"/proc/{process.pid}/exe")
                    self.assertEqual(result["file"]["sha256"], original["sha256"])
                    self.assertEqual(result["file"]["inode"], original["inode"])
                    self.assertNotEqual(result["file"]["inode"], exe.stat().st_ino)
                    self.assertEqual(result["package"]["state"], "unavailable")
                    packages.lookup.assert_not_called()
                finally:
                    process.kill()
                    process.wait(timeout=5)

    def test_package_query_failures_are_not_unowned_or_complete(self):
        packages = inventory.DebianPackages()
        packages.tool = "/fixture/dpkg-query"
        for result in [{"state": "timeout"}, {"state": "unavailable"}, {"state": "error", "exit": 2},
                       {"state": "ok", "exit": 0, "truncated": True}]:
            with patch.object(inventory, "command", return_value=result):
                self.assertEqual(packages.lookup(Path("/fixture/library.so"))["state"], "unavailable")
        with patch.object(inventory, "command", return_value={"state": "error", "exit": 1, "output": ""}):
            self.assertEqual(packages.lookup(Path("/fixture/library.so"))["state"], "unowned")

    def test_exact_package_owner_version_and_declared_license_evidence(self):
        packages = inventory.DebianPackages()
        packages.tool = "/fixture/dpkg-query"
        replies = [{"state": "ok", "exit": 0, "output": "unrelated: /other.so\nlibdemo:arm64: /fixture/library.so\n"},
                   {"state": "ok", "exit": 0, "output": "libdemo:arm64\t1.2-3ubuntu4\tarm64\tdemo\n"}]
        with patch.object(inventory, "command", side_effect=replies), patch.object(
                inventory, "copyright_evidence", return_value={"state": "recorded", "declaredLicenseFields": ["MIT"]}):
            result = packages.lookup(Path("/fixture/library.so"))
        self.assertEqual(result["packages"][0]["version"], "1.2-3ubuntu4")
        self.assertEqual(result["packages"][0]["sourcePackage"], "demo")
        self.assertEqual(result["packages"][0]["copyright"]["declaredLicenseFields"], ["MIT"])


    def brew_fixture(self, directory):
        cellar = Path(directory).resolve() / "Cellar"
        keg = cellar / "tmux" / "1.2_3"
        executable = keg / "bin" / "tmux"
        executable.parent.mkdir(parents=True)
        executable.write_bytes(b"native tool")
        sbom = keg / "sbom.spdx.json"
        sbom.write_text(json.dumps({"spdxVersion": "SPDX-2.3", "packages": [{
            "SPDXID": "SPDXRef-Archive-tmux-src", "name": "tmux", "versionInfo": "1.2", "licenseDeclared": "NOASSERTION", "licenseConcluded": "ISC"},
            {"SPDXID": "SPDXRef-Bottle-tmux", "name": "tmux", "versionInfo": "1.2_3", "licenseDeclared": "NOASSERTION", "licenseConcluded": "ISC"}]}))
        document = {"formulae": [{"name": "tmux", "license": "MIT", "installed": [
            {"version": "1.2_3", "sbom": str(sbom)}]}]}
        return cellar, executable, sbom, document

    def brew_replies(self, cellar, document):
        return [{"state": "ok", "output": str(cellar), "truncated": False},
                {"state": "ok", "output": json.dumps(document), "truncated": False}]

    def test_homebrew_exact_installed_keg_and_sbom_keep_distinct_license_evidence(self):
        with tempfile.TemporaryDirectory() as directory:
            cellar, executable, sbom, document = self.brew_fixture(directory)
            packages = inventory.HomebrewPackages()
            packages.tool = "/fixture/brew"
            with patch.object(inventory, "command", side_effect=self.brew_replies(cellar, document)) as probe:
                result = packages.lookup(executable)
                self.assertEqual(result["state"], "recorded")
                item = result["packages"][0]
                self.assertEqual(item["version"], "1.2_3")
                self.assertEqual(item["currentFormulaLicense"]["expression"], "MIT")
                evidence = item["installedSBOM"]
                self.assertEqual(evidence["state"], "recorded")
                self.assertEqual([v["licenseConcluded"] for v in evidence["packageDeclarations"]], ["ISC", "ISC"])
                self.assertEqual(evidence["file"]["sha256"], inventory.hashlib.sha256(sbom.read_bytes()).hexdigest())
                self.assertEqual([v["packageVersionMatchesKeg"] for v in evidence["packageDeclarations"]], [False, True])
                self.assertEqual(packages.lookup(executable), result)
                self.assertEqual(probe.call_count, 2)
                self.assertEqual(probe.call_args.args[0], ["/fixture/brew", "info", "--json=v2", "--formula", "tmux"])
                self.assertEqual(probe.call_args.kwargs["env"]["HOMEBREW_NO_AUTO_UPDATE"], "1")

    def test_homebrew_refuses_outside_cellar_and_symlink_escape_before_formula_query(self):
        with tempfile.TemporaryDirectory() as directory:
            cellar, executable, _, document = self.brew_fixture(directory)
            outside = Path(directory) / "outside"
            outside.write_bytes(b"unrelated")
            link = executable.parent / "escape"
            link.symlink_to(outside)
            packages = inventory.HomebrewPackages()
            packages.tool = "/fixture/brew"
            with patch.object(inventory, "command", side_effect=self.brew_replies(cellar, document)) as probe:
                self.assertEqual(packages.lookup(outside)["state"], "unowned")
                self.assertEqual(packages.lookup(link)["state"], "unowned")
                self.assertEqual(probe.call_count, 1)

    def test_homebrew_mismatched_or_incomplete_metadata_cannot_supply_attribution(self):
        with tempfile.TemporaryDirectory() as directory:
            cellar, executable, _, document = self.brew_fixture(directory)
            wrong_version = json.loads(json.dumps(document))
            wrong_version["formulae"][0]["installed"][0]["version"] = "unrelated"
            wrong_name = json.loads(json.dumps(document))
            wrong_name["formulae"][0]["name"] = "unrelated"
            bad_license = json.loads(json.dumps(document))
            bad_license["formulae"][0]["license"] = {"unexpected": "shape"}
            for bad in (wrong_version, wrong_name, bad_license, {"formulae": []}, {"formulae": document["formulae"] * 2}):
                with self.subTest(document=bad):
                    packages = inventory.HomebrewPackages()
                    packages.tool = "/fixture/brew"
                    with patch.object(inventory, "command", side_effect=self.brew_replies(cellar, bad)):
                        result = packages.lookup(executable)
                    self.assertEqual(result["state"], "unavailable")
                    self.assertNotIn("packages", result)
            for bad in ({"state": "timeout"}, {"state": "ok", "truncated": True, "output": "{}"},
                        {"state": "ok", "truncated": False, "output": "not-json"}):
                packages = inventory.HomebrewPackages()
                packages.tool, packages.cellar = "/fixture/brew", cellar
                with patch.object(inventory, "command", return_value=bad):
                    self.assertEqual(packages.lookup(executable)["state"], "unavailable")

    def test_homebrew_sbom_foreign_path_malformed_and_oversized_are_explicit(self):
        with tempfile.TemporaryDirectory() as directory:
            _, _, sbom, _ = self.brew_fixture(directory)
            outside = Path(directory) / "private"
            outside.write_text("do not read")
            with patch.object(inventory, "regular_file") as read:
                result = inventory.homebrew_sbom(sbom.parent, str(outside), "tmux")
                self.assertEqual(result["state"], "unavailable")
                read.assert_not_called()
            for contents in ("not-json", json.dumps({"spdxVersion": "SPDX-2.3", "packages": []}), "x" * ((2 << 20) + 1)):
                sbom.write_text(contents)
                self.assertEqual(inventory.homebrew_sbom(sbom.parent, str(sbom), "tmux")["state"], "unavailable")
            duplicate = {"SPDXID": "SPDXRef-Bottle-tmux", "name": "tmux", "versionInfo": "1.2_3", "licenseDeclared": "ISC", "licenseConcluded": "ISC"}
            sbom.write_text(json.dumps({"spdxVersion": "SPDX-2.3", "packages": [duplicate, duplicate]}))
            self.assertEqual(inventory.homebrew_sbom(sbom.parent, str(sbom), "tmux")["state"], "unavailable")
            sbom.unlink()
            sbom.symlink_to(outside)
            with patch.object(inventory, "regular_file") as read:
                self.assertEqual(inventory.homebrew_sbom(sbom.parent, str(sbom), "tmux")["state"], "unavailable")
                read.assert_not_called()

    def test_native_attribution_preserves_debian_failure_and_uses_brew_only_for_unowned(self):
        packages = inventory.NativePackages()
        packages.debian, packages.homebrew = Mock(), Mock()
        packages.debian.lookup.return_value = {"state": "unavailable"}
        self.assertEqual(packages.lookup(Path("/fixture"))["state"], "unavailable")
        packages.homebrew.lookup.assert_not_called()
        packages.debian.lookup.return_value = {"state": "unowned"}
        packages.homebrew.lookup.return_value = {"state": "recorded", "manager": "homebrew"}
        self.assertEqual(packages.lookup(Path("/fixture"))["manager"], "homebrew")

    def test_missing_tools_and_no_process_are_explicit_and_output_is_exclusive(self):
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "inventory.json"
            with patch("sys.argv", ["native-components.py", "--output", str(output)]), patch.object(
                    inventory.shutil, "which", return_value=None), patch("builtins.print"):
                inventory.main()
                data = json.loads(output.read_text())
                self.assertEqual(data["guacdProcess"]["state"], "not_observed")
                self.assertEqual({item["state"] for item in data["tools"].values()}, {"not_found"})
                before = output.read_bytes()
                with patch("sys.stderr", io.StringIO()), self.assertRaises(SystemExit):
                    inventory.main()
                self.assertEqual(output.read_bytes(), before)
            if os.name == "posix":
                self.assertEqual(output.stat().st_mode & 0o777, 0o600)

    def test_lost_process_does_not_write_a_success_report(self):
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "inventory.json"
            with patch("sys.argv", ["native-components.py", "--output", str(output), "--guacd-pid", "77"]), patch.object(
                    inventory.shutil, "which", return_value=None), patch.object(inventory.platform, "system", return_value="Linux"), patch.object(
                    inventory, "observe_guacd", side_effect=ProcessLookupError("Fixture process exited")), patch("sys.stderr", io.StringIO()):
                with self.assertRaises(SystemExit) as error:
                    inventory.main()
                self.assertEqual(error.exception.code, 1)
            self.assertFalse(output.exists())

    def test_process_version_requires_the_same_selected_executable(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            selected = root / "tmux"
            selected.write_bytes(b"selected executable")
            file = inventory.file_identity(selected)
            version = {"state": "ok", "output": "fixture version"}
            for match in (False, True):
                output = root / f"inventory-{match}.json"
                observed = {"state": "observed", "file": file if match else {**file, "inode": file["inode"] + 1}}
                with patch("sys.argv", ["native-components.py", "--output", str(output),
                                        "--tool", f"tmux={selected}", "--tool-pid", "tmux=77"]), patch.object(
                        inventory.platform, "system", return_value="Linux"), patch.object(
                        inventory.shutil, "which", return_value=None), patch.object(
                        inventory, "command", return_value=version), patch.object(
                        inventory, "observe_native_tool", return_value=observed), patch("builtins.print"):
                    inventory.main()
                result = json.loads(output.read_text())["runtimeProcesses"][0]
                self.assertEqual(result["versionToolMatchesExecutable"], match)
                self.assertEqual(result.get("versionProbe"), version if match else None)

    def test_tool_replacement_during_version_probe_cannot_supply_identity(self):
        with tempfile.TemporaryDirectory() as directory:
            executable = Path(directory) / "ssh"
            executable.write_bytes(b"original tool")
            output = Path(directory) / "inventory.json"

            def replace_tool(_command):
                executable.write_bytes(b"replacement tool")
                return {"state": "ok", "exit": 0, "output": "replacement version"}

            with patch("sys.argv", ["native-components.py", "--output", str(output)]), patch.object(
                    inventory.shutil, "which", side_effect=lambda name: str(executable) if name == "ssh" else None), patch.object(
                    inventory, "command", side_effect=replace_tool), patch("builtins.print"):
                inventory.main()
            data = json.loads(output.read_text())
            self.assertEqual(data["tools"]["ssh"]["state"], "unavailable")
            self.assertNotIn("versionProbe", data["tools"]["ssh"])

    @unittest.skipUnless(hasattr(os, "getuid"), "Linux account isolation uses POSIX ownership")
    def test_other_account_is_refused_before_reading_process_files(self):
        process = Mock()
        process.stat.return_value.st_uid = os.getuid() + 1
        with self.assertRaises(PermissionError):
            inventory.process_identity(process)


if __name__ == "__main__":
    unittest.main()
