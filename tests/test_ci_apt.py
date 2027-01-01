import importlib.util
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

spec = importlib.util.spec_from_file_location("ci_apt", Path(__file__).resolve().parents[1] / "scripts" / "configure-ci-apt.py")
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class AptConfigurationTest(unittest.TestCase):
    def fixture(self):
        context = tempfile.TemporaryDirectory()
        self.addCleanup(context.cleanup)
        root = Path(context.name)
        (root / "sources.list.d").mkdir()
        return root

    def test_throughput_choice_preserves_signed_sources_and_ports(self):
        root = self.fixture()
        original = "deb [signed-by=/keys/ubuntu.gpg] http://azure.archive.ubuntu.com/ubuntu noble-updates main\n"
        (root / "sources.list").write_text(original)
        (root / "sources.list.d/ports.sources").write_text("Types: deb\nURIs: https://ports.ubuntu.com/ubuntu-ports/\nSuites: noble-security\nComponents: main\nSigned-By: /keys/ports.gpg\n")
        module.configure(root, "archive.ubuntu.com")
        self.assertEqual((root / "sources.list").read_text(), original)
        self.assertIn("[signed-by=/keys/ubuntu.gpg] https://archive.ubuntu.com/ubuntu/ noble-updates main", (root / "webmux-ci-sources/ubuntu.list").read_text())
        ports = (root / "webmux-ci-sources/ubuntu.sources").read_text()
        self.assertIn("https://ports.ubuntu.com/ubuntu-ports/", ports)
        self.assertIn("Signed-By: /keys/ports.gpg", ports)
        with self.assertRaisesRegex(ValueError, "Unsupported Ubuntu mirror"):
            module.configure(root, "untrusted.invalid")
        self.assertNotIn("trusted=yes", (root / "webmux-ci-sources/ubuntu.list").read_text())

    def test_slow_live_mirror_requires_substantial_measured_alternative(self):
        filename = "pool/main/l/linux/linux-modules-extra-6.8.0-146-generic_6.8.0-146.146_amd64.deb"
        for rates, expected in [((100000, 4000000), "archive.ubuntu.com"),
                                ((100000, 190000), module.DEFAULT_MIRROR),
                                ((0, 4000000), "archive.ubuntu.com"),
                                ((0, 0), module.DEFAULT_MIRROR)]:
            with self.subTest(rates=rates), mock.patch.object(module.subprocess, "run", return_value=subprocess.CompletedProcess([], 0, "Filename: " + filename + "\n")) as command, mock.patch.object(module, "probe_mirror", side_effect=lambda host, name: rates[module.MIRRORS.index(host)]) as probe:
                self.assertEqual(module.select_mirror("6.8.0-146-generic"), expected)
                self.assertEqual(probe.call_count, 2)
                command.assert_called_once()
        for metadata in ("Filename: ../../untrusted\n", "Filename: " + filename + "\nFilename: " + filename + "\n", "Filename: https://untrusted.invalid/a.deb\n"):
            with mock.patch.object(module.subprocess, "run", return_value=subprocess.CompletedProcess([], 0, metadata)), mock.patch.object(module, "probe_mirror") as probe:
                with self.assertRaises(ValueError):
                    module.select_mirror("6.8.0-146-generic")
                probe.assert_not_called()
        with mock.patch.object(module.subprocess, "run") as command:
            with self.assertRaises(ValueError):
                module.select_mirror("6.8.0-146-generic; unsafe")
            command.assert_not_called()

    def test_range_probe_keeps_tls_deadline_and_rejects_unusable_results(self):
        filename = "pool/main/l/linux/fixture.deb"
        for code, output, accepted in [(0, "206 1048576 0.5", True), (28, "206 100000 6.0", True),
                                       (0, "200 1048576 0.5", False), (60, "206 100000 0.5", False),
                                       (0, "206 1048577 0.5", False), (0, "206 100000 nan", False),
                                       (0, "206 100000 0", False), (0, "206 1 0.5", False),
                                       (0, "invalid", False)]:
            with self.subTest(output=output, code=code), mock.patch.object(module.subprocess, "run", return_value=subprocess.CompletedProcess([], code, output)) as run:
                self.assertEqual(module.probe_mirror(module.DEFAULT_MIRROR, filename) > 0, accepted)
                argv = run.call_args.args[0]
                self.assertEqual(argv[:2], ["curl", "--disable"])
                self.assertNotIn("--insecure", argv)
                self.assertNotIn("--location", argv)
                self.assertEqual(argv[argv.index("--proto") + 1], "=https")
                self.assertEqual(argv[argv.index("--max-time") + 1], "6")
                self.assertLessEqual(run.call_args.kwargs["timeout"], 9)
        with mock.patch.object(module.subprocess, "run", side_effect=subprocess.TimeoutExpired("curl", 9)):
            self.assertEqual(module.probe_mirror(module.DEFAULT_MIRROR, filename), 0)
        for host, name in [("untrusted.invalid", filename), (module.DEFAULT_MIRROR, "../../etc/shadow")]:
            with mock.patch.object(module.subprocess, "run") as run:
                with self.assertRaises(ValueError):
                    module.probe_mirror(host, name)
                run.assert_not_called()

    def test_hosted_mirrors_use_azure_without_redirecting_arm64_ports(self):
        # Both runner formats and release/security pockets must avoid the
        # central endpoints; ARM64 needs the separate ports archive.
        for uri in [
            "http://azure.archive.ubuntu.com/ubuntu",
            "https://azure.archive.ubuntu.com/ubuntu/",
            "http://archive.ubuntu.com/ubuntu",
            "https://security.ubuntu.com/ubuntu/",
            "mirror+file:/etc/apt/apt-mirrors.txt",
            "mirror+file:/etc/apt/apt-mirrors-security.txt",
        ]:
            with self.subTest(uri=uri):
                self.assertEqual(module.ubuntu_uri(uri), "https://azure.archive.ubuntu.com/ubuntu/")
        self.assertEqual(module.ubuntu_uri("http://ports.ubuntu.com/ubuntu-ports"),
                         "https://ports.ubuntu.com/ubuntu-ports/")

    def test_legacy_sources_preserve_suites_keys_and_third_parties(self):
        root = self.fixture()
        original = "deb [arch=amd64 signed-by=/keys/ubuntu.gpg] http://azure.archive.ubuntu.com/ubuntu jammy main\ndeb http://security.ubuntu.com/ubuntu jammy-security main\ndeb http://127.0.0.1:9/unavailable stable main\n"
        source = root / "sources.list"
        source.write_text(original)
        module.configure(root)
        self.assertEqual(source.read_text(), original)
        selected = (root / "webmux-ci-sources/ubuntu.list").read_text()
        self.assertIn("[arch=amd64 signed-by=/keys/ubuntu.gpg] https://azure.archive.ubuntu.com/ubuntu/ jammy main", selected)
        self.assertIn("https://azure.archive.ubuntu.com/ubuntu/ jammy-security main", selected)
        self.assertNotIn("unavailable", selected)
        settings = (root / "apt.conf.d/99-webmux-ci-network").read_text()
        for setting in ['Acquire::https::Timeout "30";', 'Dpkg::Lock::Timeout "120";', 'APT::Update::Error-Mode "any";', 'Dir::Etc::sourcelist "-";']:
            self.assertIn(setting, settings)
        self.assertNotIn("AllowUnauthenticated", settings)
        self.assertNotIn("AllowInsecure", settings)

    def test_mixed_deb822_retains_keys_and_excludes_vendor_uris(self):
        root = self.fixture()
        source = root / "sources.list.d/mixed.sources"
        original = "Types: deb\nURIs: mirror+file:/etc/apt/apt-mirrors.txt\n https://packages.microsoft.com/ubuntu/22.04/prod\nSuites: noble noble-updates\nComponents: main universe\nArchitectures: amd64\nSigned-By: /keys/ubuntu.gpg\n\nTypes: deb\nURIs: https://security.ubuntu.com/ubuntu\nSuites: noble-security\nComponents: main\nSigned-By:\n -----BEGIN PGP PUBLIC KEY BLOCK-----\n .\n key-body\n -----END PGP PUBLIC KEY BLOCK-----\n"
        source.write_text(original)
        mirror = root / "apt-mirrors.txt"
        mirror.write_text("http://azure.archive.ubuntu.com/ubuntu/\n")
        module.configure(root)
        selected = (root / "webmux-ci-sources/ubuntu.sources").read_text()
        self.assertEqual(source.read_text(), original)
        self.assertEqual(mirror.read_text(), "http://azure.archive.ubuntu.com/ubuntu/\n")
        self.assertNotIn("microsoft", selected)
        for value in ["URIs: https://azure.archive.ubuntu.com/ubuntu/", "Suites: noble noble-updates", "Architectures: amd64", "Signed-By: /keys/ubuntu.gpg", "Signed-By: \n -----BEGIN PGP PUBLIC KEY BLOCK-----\n .\n key-body\n -----END PGP PUBLIC KEY BLOCK-----"]:
            self.assertIn(value, selected)

    def test_disabled_and_lookalike_sources_do_not_become_ubuntu(self):
        for uri in ["https://azure.archive.ubuntu.com.evil.invalid/ubuntu", "https://azure.archive.ubuntu.com/ubuntu-evil", "https://user@azure.archive.ubuntu.com/ubuntu", "https://archive.ubuntu.com.evil.invalid/ubuntu", "https://archive.ubuntu.com/ubuntu-evil", "https://user@archive.ubuntu.com/ubuntu", "https://archive.ubuntu.com:443/ubuntu", "https://archive.ubuntu.com/ubuntu?mirror=evil"]:
            self.assertIsNone(module.ubuntu_uri(uri), uri)
        root = self.fixture()
        (root / "sources.list.d/disabled.sources").write_text("Types: deb\nURIs: https://archive.ubuntu.com/ubuntu\nSuites: jammy\nEnabled: no\n")
        with self.assertRaisesRegex(ValueError, "No enabled"):
            module.configure(root)
        self.assertFalse((root / "apt.conf.d").exists())

    def test_signature_bypass_is_refused(self):
        for text in ["deb [trusted=yes] https://archive.ubuntu.com/ubuntu jammy main\n", "deb [allow-insecure=true] https://archive.ubuntu.com/ubuntu jammy main\n"]:
            with self.assertRaisesRegex(ValueError, "signature"):
                module.legacy_sources(text)
        for flag in ["Trusted", "Allow-Insecure", "Allow-Weak", "Allow-Downgrade-To-Insecure"]:
            with self.assertRaisesRegex(ValueError, "signature"):
                module.deb822_sources(f"Types: deb\nURIs: https://archive.ubuntu.com/ubuntu\nSuites: jammy\n{flag}: yes\n")

    def test_idempotence_and_private_symlink_refusal(self):
        root = self.fixture()
        (root / "sources.list").write_text("deb https://archive.ubuntu.com/ubuntu jammy main\n")
        module.configure(root)
        first = {p: p.read_bytes() for p in root.rglob("*") if p.is_file()}
        module.configure(root)
        self.assertEqual(first, {p: p.read_bytes() for p in root.rglob("*") if p.is_file()})
        private = root / "webmux-ci-sources/ubuntu.list"
        private.unlink()
        private.symlink_to(root / "sources.list")
        with self.assertRaisesRegex(ValueError, "symlink"):
            module.configure(root)

    def test_ci_snapshot_clears_stale_formats_in_both_directions(self):
        root = self.fixture()
        legacy = root / "sources.list"
        modern = root / "sources.list.d/ubuntu.sources"
        legacy_text = "deb [signed-by=/keys/ubuntu.gpg] https://archive.ubuntu.com/ubuntu jammy main\n"
        modern_text = "Types: deb\nURIs: https://security.ubuntu.com/ubuntu\nSuites: jammy-security\nComponents: main\nSigned-By: /keys/ubuntu.gpg\n"
        legacy.write_text(legacy_text)
        module.configure(root)
        selected = root / "webmux-ci-sources"
        original_selection = (selected / "ubuntu.list").read_bytes()
        self.assertTrue(original_selection)
        self.assertEqual(legacy.read_text(), legacy_text)
        legacy.unlink()
        modern.write_text(modern_text)
        module.configure(root)
        self.assertEqual((selected / "ubuntu.list").read_bytes(), b"")
        self.assertIn("jammy-security", (selected / "ubuntu.sources").read_text())
        self.assertIn("Signed-By: /keys/ubuntu.gpg", (selected / "ubuntu.sources").read_text())
        self.assertEqual(modern.read_text(), modern_text)
        before = {p.name: p.read_bytes() for p in selected.iterdir()}
        module.configure(root)
        self.assertEqual(before, {p.name: p.read_bytes() for p in selected.iterdir()})
        modern.unlink()
        legacy.write_text(legacy_text)
        module.configure(root)
        self.assertEqual((selected / "ubuntu.sources").read_bytes(), b"")
        self.assertEqual((selected / "ubuntu.list").read_bytes(), original_selection)
        self.assertEqual(legacy.read_text(), legacy_text)

    def test_ci_scope_refuses_vendor_only_and_duplicate_uri_fields_without_writes(self):
        for text, error in [
            ("Types: deb\nURIs: https://vendor.invalid/ubuntu\nSuites: jammy\nComponents: main\n", "No enabled official Ubuntu"),
            ("Types: deb\nURIs: https://archive.ubuntu.com/ubuntu\nURIs: https://vendor.invalid/ubuntu\nSuites: jammy\n", "Duplicate deb822 field"),
        ]:
            with self.subTest(error=error):
                root = self.fixture()
                source = root / "sources.list.d/vendor.sources"
                source.write_text(text)
                with self.assertRaisesRegex(ValueError, error):
                    module.configure(root)
                self.assertEqual(source.read_text(), text)
                self.assertFalse((root / "webmux-ci-sources").exists())
                self.assertFalse((root / "apt.conf.d").exists())

    def test_disabled_mixed_ports_metadata_is_preserved_without_activation(self):
        root = self.fixture()
        (root / "sources.list").write_text("deb https://archive.ubuntu.com/ubuntu jammy main\n")
        source = root / "sources.list.d/mixed.sources"
        key = "Signed-By:\n -----BEGIN PGP PUBLIC KEY BLOCK-----\n .\n fixture-key\n -----END PGP PUBLIC KEY BLOCK-----\n"
        original = ("Types: deb deb-src\nURIs: http://ports.ubuntu.com/ubuntu-ports\n# alternate mirror\n https://vendor.invalid/packages\n"
                    "Suites: noble noble-updates\nComponents: main universe\nArchitectures: arm64\nEnabled: no\n" + key)
        source.write_text(original)
        module.configure(root)
        selected = root / "webmux-ci-sources/ubuntu.sources"
        self.assertEqual(source.read_text(), original)
        self.assertEqual(selected.read_bytes(), b"")
        enabled = original.replace("Enabled: no", "Enabled: yes")
        source.write_text(enabled)
        module.configure(root)
        result = selected.read_text()
        for value in ["Types: deb deb-src\n", "URIs: https://ports.ubuntu.com/ubuntu-ports/\n",
                      "Suites: noble noble-updates\n", "Components: main universe\n", "Architectures: arm64\n", "Enabled: yes\n",
                      key.replace("Signed-By:\n", "Signed-By: \n", 1)]:
            self.assertIn(value, result)
        self.assertNotIn("vendor.invalid", result)
        self.assertEqual(source.read_text(), enabled)

    def test_system_entrypoint_requires_explicit_ci_context(self):
        env = {key: value for key, value in os.environ.items() if key != "GITHUB_ACTIONS"}
        result = subprocess.run([sys.executable, str(Path(module.__file__)), "/etc/apt"],
                                env=env, text=True, capture_output=True, timeout=5)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("restricted to ephemeral GitHub CI", result.stderr)

    def test_usb_initial_metadata_timeout_tries_other_official_mirror(self):
        kernel = "6.8.0-146-generic"
        azure, central = module.MIRRORS
        update = ["timeout", "--kill-after=5s", "45s", "apt-get", "update"]
        for fallback_code in (0, 100):
            with self.subTest(fallback_code=fallback_code):
                root = self.fixture()
                source = "deb [signed-by=/keys/ubuntu.gpg] https://{mirror}/ubuntu/ noble-updates main\n"
                (root / "sources.list").write_text(source.format(mirror=azure))
                selected = root / "webmux-ci-sources/ubuntu.list"
                events = []

                def run(command, *, check=False):
                    if command == update:
                        mirror, code = (azure, 124) if not events else (central, fallback_code)
                        self.assertEqual(selected.read_text(), source.format(mirror=mirror))
                        events.append(("update", mirror))
                    else:
                        events.append(("download" if "--download-only" in command else "install", central))
                        self.assertEqual(selected.read_text(), source.format(mirror=central))
                        code = 0
                    result = subprocess.CompletedProcess(command, code)
                    if check:
                        result.check_returncode()
                    return result

                def select(requested_kernel):
                    self.assertEqual(requested_kernel, kernel)
                    events.append(("select", central))
                    return central

                with mock.patch.object(module, "select_mirror", side_effect=select), mock.patch.object(module.subprocess, "run", side_effect=run):
                    if fallback_code:
                        with self.assertRaisesRegex(RuntimeError, "index refresh failed on both official Ubuntu mirrors"):
                            module.provision_usb_packages(root, kernel)
                    else:
                        module.provision_usb_packages(root, kernel)

                expected = [("update", azure), ("update", central)]
                if not fallback_code:
                    expected += [("select", central), ("download", central), ("install", central)]
                self.assertEqual(events, expected)

    def test_usb_acquisition_bounds_fallback_and_offline_install(self):
        kernel = "6.8.0-146-generic"
        azure, central = module.MIRRORS
        for preferred, download_codes, install_code, expected_mirrors in [
            (azure, [0], 0, [azure]),
            (azure, [124, 0], 0, [azure, central]),
            (central, [124, 0], 0, [central, azure]),
            (azure, [137, 124], 0, [azure, central]),
            (azure, [0], 100, [azure]),
        ]:
            with self.subTest(preferred=preferred, downloads=download_codes, install=install_code):
                root = self.fixture()
                original = "deb [signed-by=/keys/ubuntu.gpg] https://archive.ubuntu.com/ubuntu noble-updates main\n"
                (root / "sources.list").write_text(original)
                downloads, installs, refreshed = [], [], []

                def run(command, *, check=False):
                    source = (root / "webmux-ci-sources/ubuntu.list").read_text()
                    self.assertIn("signed-by=/keys/ubuntu.gpg", source)
                    mirror = next(host for host in module.MIRRORS if f"https://{host}/" in source)
                    code = 0
                    if command[-1] == "update":
                        self.assertEqual(command, ["timeout", "--kill-after=5s", "45s", "apt-get", "update"])
                        refreshed.append(mirror)
                    elif "--download-only" in command:
                        budget = "75s" if not downloads else "300s"
                        self.assertEqual(command[:4], ["timeout", "--kill-after=5s", budget, "apt-get"])
                        self.assertEqual(refreshed[-1], mirror)
                        archive = Path(command[5].split("=", 1)[1])
                        self.assertEqual(list(archive.iterdir()), [])
                        self.assertEqual(archive.stat().st_mode & 0o777, 0o755)
                        code = download_codes[len(downloads)]
                        downloads.append((mirror, archive, command[7:]))
                        (archive / "fixture.deb").touch()
                    else:
                        self.assertEqual(command[:2], ["apt-get", "-o"])
                        self.assertTrue(check)
                        self.assertEqual(command[3], "--no-download")
                        mirror_used, archive, packages = downloads[-1]
                        self.assertEqual(mirror, mirror_used)
                        self.assertEqual(command[2], f"Dir::Cache::archives={archive}")
                        self.assertEqual(command[4:], packages)
                        self.assertTrue((archive / "fixture.deb").exists())
                        installs.append(mirror)
                        code = install_code
                    if check and code != 0:
                        raise subprocess.CalledProcessError(code, command)
                    return subprocess.CompletedProcess(command, code)

                with mock.patch.object(module, "select_mirror", return_value=preferred), mock.patch.object(module.subprocess, "run", side_effect=run):
                    if all(download_codes):
                        with self.assertRaisesRegex(RuntimeError, "both official Ubuntu mirrors"):
                            module.provision_usb_packages(root, kernel)
                    elif install_code:
                        with self.assertRaises(subprocess.CalledProcessError):
                            module.provision_usb_packages(root, kernel)
                    else:
                        module.provision_usb_packages(root, kernel)
                self.assertEqual([mirror for mirror, _, _ in downloads], expected_mirrors)
                self.assertEqual(len({path for _, path, _ in downloads}), len(downloads))
                self.assertTrue(all(not path.exists() for _, path, _ in downloads))
                self.assertEqual(installs, [] if all(download_codes) else [expected_mirrors[-1]])
                for _, _, packages in downloads:
                    for package in ("image", "modules-extra", "tools", "headers"):
                        self.assertIn(f"linux-{package}-{kernel}", packages)
                self.assertEqual((root / "sources.list").read_text(), original)

    def test_unsupported_configuration_paths_refuse_before_output_writes(self):
        for character in ['"', '\\', '\r', '\n']:
            for existing in [False, True]:
                with self.subTest(character=repr(character), existing=existing):
                    root = self.fixture() / f"unsupported{character}path"
                    root.mkdir()
                    (root / "sources.list").write_text("deb https://archive.ubuntu.com/ubuntu jammy main\n")
                    if existing:
                        (root / "webmux-ci-sources").mkdir()
                        (root / "webmux-ci-sources/ubuntu.list").write_text("retained legacy snapshot\n")
                        (root / "webmux-ci-sources/ubuntu.sources").write_text("retained modern snapshot\n")
                        (root / "apt.conf.d").mkdir()
                        (root / "apt.conf.d/99-webmux-ci-network").write_text("retained network settings\n")

                    def snapshot():
                        return {p.relative_to(root): None if p.is_dir() else p.read_bytes()
                                for p in root.rglob("*")}

                    before = snapshot()
                    with self.assertRaisesRegex(ValueError, "Unsupported APT configuration path"):
                        module.configure(root)
                    self.assertEqual(snapshot(), before)

    def test_effective_apt_selection_preserves_signed_ubuntu_and_ignores_dead_feed(self):
        if not shutil.which("apt-get"):
            self.skipTest("APT executable unavailable on this platform")
        root = self.fixture() / "APT state with spaces"
        (root / "sources.list.d").mkdir(parents=True)
        (root / "sources.list").write_text("deb [signed-by=/keys/ubuntu.gpg] https://archive.ubuntu.com/ubuntu jammy main\n")
        (root / "sources.list.d/vendor.list").write_text("deb http://127.0.0.1:9/unavailable stable main\n")
        (root / "sources.list.d/security.sources").write_text("Types: deb\nURIs: https://security.ubuntu.com/ubuntu\nSuites: jammy-security\nComponents: main\nSigned-By: /keys/ubuntu.gpg\n")
        module.configure(root)
        lists = root / "lists"
        lists.mkdir()
        result = subprocess.run(["apt-get", "-c", str(root / "apt.conf.d/99-webmux-ci-network"), "-o", f"Dir::State::Lists={lists}", "-o", "Debug::NoLocking=1", "update", "--print-uris"], text=True, capture_output=True, timeout=15)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("https://azure.archive.ubuntu.com/ubuntu/dists/jammy/InRelease", result.stdout)
        self.assertIn("https://azure.archive.ubuntu.com/ubuntu/dists/jammy-security/InRelease", result.stdout)
        self.assertNotIn("127.0.0.1", result.stdout)
        self.assertNotIn("unavailable", result.stdout)


if __name__ == "__main__":
    unittest.main()
