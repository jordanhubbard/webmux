#!/usr/bin/env python3
"""Record local native tool identities and an optional live Linux guacd inventory.

This is an observation, not a vulnerability scan or a complete deployment SBOM.
No process arguments, environment, credentials or network destinations are read.
"""
import argparse
from contextlib import contextmanager
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import stat
import subprocess
import time

TOOLS = {"ssh": ["-V"], "mosh": ["--version"], "mosh-client": ["--version"],
         "mosh-server": ["--version"], "tmux": ["-V"], "guacd": ["-v"]}
RUNTIME_TOOLS = ("ssh", "mosh-client", "mosh-server", "tmux")
MAX_MAPS = 2 << 20


@contextmanager
def regular_file(path):
    """Refuse special files without waiting for a FIFO writer or reading devices.

    Validate the opened descriptor, rather than a preceding path stat: the path
    can be replaced between validation and open. NONBLOCK has no effect on
    regular files; BINARY preserves byte hashes on Windows.
    """
    if not stat.S_ISREG(os.stat(path).st_mode):
        raise ValueError(f"Not a regular file: {path}")
    flags = os.O_RDONLY | getattr(os, "O_NONBLOCK", 0) | getattr(os, "O_BINARY", 0)
    with os.fdopen(os.open(path, flags), "rb") as source:
        if not stat.S_ISREG(os.fstat(source.fileno()).st_mode):
            raise ValueError(f"Not a regular file: {path}")
        yield source


def command(argv, timeout=5, env=None):
    try:
        result = subprocess.run(argv, capture_output=True, text=True, errors="replace", timeout=timeout, env=env)
        output = result.stdout + result.stderr
        return {"state": "ok" if result.returncode == 0 else "error", "exit": result.returncode,
                "output": output[:16384], "truncated": len(output) > 16384}
    except subprocess.TimeoutExpired:
        return {"state": "timeout"}
    except OSError as error:
        return {"state": "unavailable", "error": str(error)}


def file_identity(path, deadline=None):
    """Hash a stable on-disk file; never claim these are mapped process bytes."""
    return hash_file_identity(Path(path).resolve(strict=True), deadline)


def hash_file_identity(path, deadline=None):
    deadline = deadline or time.monotonic() + 5
    value = hashlib.sha256()
    with regular_file(path) as source:
        before = os.fstat(source.fileno())
        if before.st_size > 512 << 20:
            raise ValueError(f"File exceeds hash bound: {path}")
        for chunk in iter(lambda: source.read(1 << 20), b""):
            if time.monotonic() > deadline:
                raise TimeoutError(f"Hash deadline: {path}")
            value.update(chunk)
        after = os.fstat(source.fileno())
    key = lambda value: (value.st_dev, value.st_ino, value.st_size, value.st_mtime_ns, value.st_ctime_ns)
    if key(before) != key(after) or key(after) != key(path.stat()):
        raise RuntimeError(f"File changed while hashing: {path}")
    return {"path": str(path), "sha256": value.hexdigest(), "bytes": after.st_size,
            "device": after.st_dev, "inode": after.st_ino}


def parse_maps(text):
    """Keep mapped file identities; deleted mappings cannot identify current files."""
    mappings = {}
    for line in text.splitlines():
        parts = line.split(None, 5)
        if len(parts) < 5:
            raise ValueError("Malformed process mapping")
        if len(parts) == 5 or not parts[5].startswith("/"):
            continue
        path = parts[5]
        # proc's newline escape is ambiguous with a literal backslash-octal
        # filename. Do not turn ambiguous text into another file lookup.
        if re.search(r"\\[0-7]{3}", path):
            raise ValueError("Escaped mapping path requires manual inventory")
        deleted = path.endswith(" (deleted)")
        if deleted:
            path = path[:-10]
        device = parts[3].split(":")
        if len(device) != 2:
            raise ValueError("Malformed mapping device")
        identity = (int(device[0], 16), int(device[1], 16), int(parts[4]))
        key = (path, identity, deleted)
        mappings[key] = {"path": path, "mappedDeviceMajor": identity[0],
                         "mappedDeviceMinor": identity[1], "mappedInode": identity[2], "deleted": deleted}
    return sorted(mappings.values(), key=lambda item: (item["path"], item["mappedInode"]))


def process_identity(proc):
    if proc.stat().st_uid != os.getuid():
        raise PermissionError("Select a process owned by the current account")
    stat = (proc / "stat").read_text()
    # comm may contain spaces or ')'; starttime is field 22 after the final ')'.
    fields = stat[stat.rfind(")") + 2:].split()
    if len(fields) < 20:
        raise ValueError("Malformed process identity")
    exe = (proc / "exe").stat()
    return (fields[19], exe.st_dev, exe.st_ino)


def copyright_evidence(package):
    path = Path("/usr/share/doc") / package.split(":")[0] / "copyright"
    try:
        with regular_file(path) as source:
            data = source.read((512 << 10) + 1)
        if len(data) > 512 << 10:
            return {"state": "too_large", "path": str(path)}
        licenses = sorted(set(re.findall(r"^License:[ \t]*([^\r\n]+)", data.decode("utf-8", errors="replace"), re.M)))
        return {"state": "recorded", "path": str(path), "sha256": hashlib.sha256(data).hexdigest(),
                "declaredLicenseFields": [value[:256] for value in licenses[:100]],
                "licenseFieldsTruncated": len(licenses) > 100 or any(len(value) > 256 for value in licenses),
                "scope": "Distributor copyright document; fields are declarations, not a license determination"}
    except (OSError, ValueError) as error:
        return {"state": "unavailable", "error": str(error)}


class DebianPackages:
    """Attribute exact paths using dpkg, including verified usr-merge aliases."""
    def __init__(self):
        self.tool = shutil.which("dpkg-query")
        self.cache = {}
        self.deadline = time.monotonic() + 60

    def lookup(self, path):
        if time.monotonic() > self.deadline:
            return {"state": "unavailable", "reason": "Package inventory deadline reached"}
        if not self.tool:
            return {"state": "unsupported", "reason": "No dpkg database; use the distributor's package inventory"}
        candidates = [str(path)]
        if str(path).startswith(("/usr/lib/", "/usr/bin/", "/usr/sbin/")):
            alias = Path(str(path)[4:])
            if alias.exists() and alias.samefile(path):
                candidates.append(str(alias))
        owners = set()
        for candidate in candidates:
            result = command([self.tool, "--search", candidate])
            if result["state"] == "timeout" or result.get("truncated"):
                return {"state": "unavailable", "reason": "Package path query incomplete"}
            if result["state"] not in ("ok", "error") or result.get("exit") not in (0, 1):
                return {"state": "unavailable", "reason": "Package database query failed"}
            for line in result.get("output", "").splitlines():
                owner, separator, owned_path = line.partition(": ")
                if separator and owned_path == candidate:
                    owners.update(p for p in owner.split(", ") if re.fullmatch(r"[a-z0-9][a-z0-9+.-]*(?::[a-z0-9-]+)?", p))
        if not owners:
            return {"state": "unowned", "reason": "No exact dpkg path owner; retain source-build provenance separately"}
        packages = []
        for owner in sorted(owners):
            if owner not in self.cache:
                result = command([self.tool, "--show", "--showformat=${binary:Package}\t${Version}\t${Architecture}\t${source:Package}\n", owner])
                fields = result.get("output", "").strip().split("\t")
                if result["state"] == "ok" and not result.get("truncated") and len(fields) == 4:
                    self.cache[owner] = {"name": fields[0], "version": fields[1], "architecture": fields[2],
                                         "sourcePackage": fields[3], "copyright": copyright_evidence(owner)}
                else:
                    self.cache[owner] = {"name": owner, "state": "metadata_unavailable"}
            packages.append(self.cache[owner])
        return {"state": "recorded", "packages": packages,
                "scope": "Package database attribution; does not prove unmodified package bytes"}



def homebrew_sbom(keg, selected, formula):
    """Record declarations from this keg's SBOM, never an arbitrary metadata path."""
    if not isinstance(selected, str):
        return {"state": "unavailable", "reason": "Installed keg has no SBOM path"}
    expected = keg / "sbom.spdx.json"
    try:
        if Path(selected) != expected or expected.resolve(strict=True).parent != keg:
            return {"state": "unavailable", "reason": "SBOM path does not select this keg"}
        with regular_file(expected) as source:
            before = os.fstat(source.fileno())
            if before.st_size > 2 << 20:
                return {"state": "unavailable", "reason": "SBOM exceeds bounds"}
            data = source.read((2 << 20) + 1)
            after = os.fstat(source.fileno())
        key = lambda item: (item.st_dev, item.st_ino, item.st_size, item.st_mtime_ns, item.st_ctime_ns)
        if len(data) > 2 << 20 or key(before) != key(after) or key(after) != key(expected.stat()):
            return {"state": "unavailable", "reason": "SBOM exceeds bounds or changed"}
        identity = {"path": str(expected), "sha256": hashlib.sha256(data).hexdigest(), "bytes": len(data)}
        value = json.loads(data)
        if not isinstance(value, dict) or value.get("spdxVersion") not in ("SPDX-2.2", "SPDX-2.3"):
            raise ValueError("Unsupported SBOM")
        packages = value.get("packages")
        if not isinstance(packages, list) or len(packages) > 1000:
            raise ValueError("Invalid package inventory")
        matches = [p for p in packages if isinstance(p, dict) and p.get("name") == formula]
        if not matches or len(matches) > 16:
            raise ValueError("Missing or excessive SBOM declarations")
        declarations, identifiers = [], set()
        # A Homebrew SBOM can identify both source archive and bottle with the
        # same name. Retain both declarations by SPDX ID, without guessing
        # that one is the installed binary or collapsing differing licenses.
        for package in matches:
            fields = {key: package.get(key) for key in ("SPDXID", "name", "versionInfo", "licenseDeclared", "licenseConcluded")}
            if any(not isinstance(v, str) or not v or len(v) > 4096 for v in fields.values()):
                raise ValueError("Invalid SBOM declarations")
            identifier = fields["SPDXID"]
            if not re.fullmatch(r"SPDXRef-[A-Za-z0-9.-]{1,256}", identifier) or identifier in identifiers:
                raise ValueError("Ambiguous SBOM identity")
            identifiers.add(identifier)
            fields["packageVersionMatchesKeg"] = fields["versionInfo"] == keg.name
            declarations.append(fields)
        return {"state": "recorded", "file": identity, "packageDeclarations": declarations,
                "scope": "Installed keg SBOM declarations only; not a legal determination, file attestation or current linked-library inventory"}
    except (OSError, RuntimeError, ValueError, RecursionError):
        return {"state": "unavailable", "reason": "Installed SBOM could not be verified"}


class HomebrewPackages:
    """Attribute only an exact installed version inside the selected brew Cellar."""
    def __init__(self):
        self.tool = shutil.which("brew")
        self.cellar = None
        self.cache = {}
        self.deadline = time.monotonic() + 60
        self.env = {**os.environ, "HOMEBREW_NO_AUTO_UPDATE": "1", "HOMEBREW_NO_ANALYTICS": "1"}

    def lookup(self, path):
        if not self.tool:
            return {"state": "unsupported", "reason": "No Homebrew executable selected"}
        if time.monotonic() > self.deadline:
            return {"state": "unavailable", "reason": "Package inventory deadline reached"}
        try:
            if self.cellar is None:
                result = command([self.tool, "--cellar"], env=self.env)
                selected = result.get("output", "").strip()
                if result["state"] != "ok" or result.get("truncated") or not Path(selected).is_absolute():
                    raise ValueError("Cellar unavailable")
                self.cellar = Path(selected).resolve(strict=True)
            try:
                parts = Path(path).resolve(strict=True).relative_to(self.cellar).parts
            except ValueError:
                return {"state": "unowned", "reason": "Path is outside the selected Homebrew Cellar"}
            if len(parts) < 3 or any(not re.fullmatch(r"[A-Za-z0-9@+_.-]{1,128}", p) or p.startswith("-") for p in parts[:2]):
                raise ValueError("Invalid keg selection")
            formula, version = parts[:2]
            key = (formula, version)
            if key not in self.cache:
                # --installed selects ALL formulae even with a name argument.
                # Query one formula, then require its exact installed keg below.
                result = command([self.tool, "info", "--json=v2", "--formula", formula], env=self.env)
                if result["state"] != "ok" or result.get("truncated"):
                    raise ValueError("Formula query incomplete")
                document = json.loads(result["output"])
                formulae = document.get("formulae") if isinstance(document, dict) else None
                if not isinstance(formulae, list) or len(formulae) != 1:
                    raise ValueError("Ambiguous formula metadata")
                metadata = formulae[0]
                if not isinstance(metadata, dict) or metadata.get("name") != formula or not isinstance(metadata.get("installed"), list):
                    raise ValueError("Wrong formula")
                installed = [v for v in metadata["installed"] if isinstance(v, dict) and v.get("version") == version]
                if len(installed) != 1:
                    raise ValueError("Exact installed version unavailable")
                license_value = metadata.get("license")
                if license_value is not None and (not isinstance(license_value, str) or len(license_value) > 4096):
                    raise ValueError("Invalid license declaration")
                self.cache[key] = {"state": "recorded", "manager": "homebrew", "packages": [{
                    "name": formula, "version": version,
                    "currentFormulaLicense": {"state": "declared" if license_value else "unknown", "expression": license_value,
                        "scope": "Current formula declaration, which may differ from the installed version"},
                    "installedSBOM": homebrew_sbom(self.cellar / formula / version, installed[0].get("sbom"), formula)}],
                    "scope": "Exact installed Cellar version from Homebrew metadata; not proof of unmodified package bytes or license approval"}
            return self.cache[key]
        except (OSError, RuntimeError, ValueError, RecursionError):
            return {"state": "unavailable", "reason": "Homebrew package attribution could not be verified"}


class NativePackages:
    def __init__(self):
        self.debian, self.homebrew = DebianPackages(), HomebrewPackages()

    def lookup(self, path):
        result = self.debian.lookup(path)
        if result["state"] in ("unsupported", "unowned"):
            brew = self.homebrew.lookup(path)
            if brew["state"] not in ("unsupported", "unowned"):
                return brew
        return result


def observe_native_tool(name, pid, packages, proc_root=Path("/proc")):
    proc = proc_root / str(pid)
    before = process_identity(proc)
    exe_link = proc / "exe"
    executable = os.readlink(exe_link)
    # procfs appends this marker to unlinked executables. Check the inode
    # too, so a live file literally named "tmux (deleted)" cannot qualify.
    unlinked = executable.endswith(" (deleted)") and exe_link.stat().st_nlink == 0
    original_path = Path(executable.removesuffix(" (deleted)") if unlinked else executable)
    if not original_path.is_absolute() or original_path.name != name:
        raise ValueError(f"Selected PID must be a live {name} executable")
    identity = hash_file_identity(exe_link) if unlinked else file_identity(original_path)
    if (identity["device"], identity["inode"]) != before[1:]:
        raise RuntimeError("Native process executable does not match the on-disk file")
    if unlinked:
        package = {"state": "unavailable", "reason": "The live executable is unlinked"}
    else:
        package = packages.lookup(Path(identity["path"]))
    if before != process_identity(proc) or executable != os.readlink(exe_link):
        raise RuntimeError("Native process identity changed during observation")
    result = {"state": "observed", "tool": name, "pid": pid, "startTicks": before[0],
              "file": identity, "package": package}
    if unlinked:
        result.update(unlinked=True, formerPath=str(original_path))
    return result


def observe_guacd(pid, packages, proc_root=Path("/proc")):
    proc = proc_root / str(pid)
    before = process_identity(proc)
    executable = os.readlink(proc / "exe")
    if Path(executable).name != "guacd":
        raise ValueError("Selected PID must be a live guacd executable")
    with (proc / "maps").open("rb") as source:
        data = source.read(MAX_MAPS + 1)
    if len(data) > MAX_MAPS:
        raise ValueError("Process mapping inventory exceeds its bound")
    mappings = parse_maps(data.decode("utf-8", errors="strict"))
    files = []
    deadline = time.monotonic() + 90
    if len(mappings) > 512:
        raise ValueError("Process mapped-file inventory exceeds its bound")
    for mapping in mappings:
        item = {**mapping, "state": "deleted" if mapping["deleted"] else "unavailable"}
        if not mapping["deleted"]:
            try:
                # Fonts and other data mappings are not native executable
                # components. Read only the ELF magic before hashing a file.
                with regular_file(mapping["path"]) as source:
                    if source.read(4) != b"\x7fELF":
                        continue
                identity = file_identity(mapping["path"], deadline)
                if (os.major(identity["device"]), os.minor(identity["device"]), identity["inode"]) != (
                        mapping["mappedDeviceMajor"], mapping["mappedDeviceMinor"], mapping["mappedInode"]):
                    item["state"] = "replaced_on_disk"
                else:
                    item.update(state="recorded", file=identity, package=packages.lookup(Path(identity["path"])))
            except (OSError, RuntimeError, ValueError) as error:
                item["error"] = str(error)
        files.append(item)
    if before != process_identity(proc):
        raise RuntimeError("guacd identity changed during observation; no stable inventory")
    plugins = [item["path"] for item in files if Path(item["path"]).name.startswith("libguac-client-")]
    return {"state": "observed", "pid": pid, "startTicks": before[0], "executable": executable,
            "mapsSHA256": hashlib.sha256(data).hexdigest(), "mappedFiles": files, "observedPlugins": plugins,
            "scope": "One maps snapshot of this process only, including observed plugins. Hashes describe matching on-disk files, not memory contents. Unloaded plugins, other workers, remote endpoints and future loads are not inventoried."}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, required=True, help="new private JSON file; never overwritten")
    parser.add_argument("--guacd-pid", type=int, help="your active Linux guacd connection worker, after plugin loading")
    parser.add_argument("--tool", action="append", default=[], metavar="NAME=PATH", help="explicit executable for " + ", ".join(TOOLS))
    parser.add_argument("--tool-pid", action="append", default=[], metavar="NAME=PID",
                        help="observe a Linux process owned by your account for " + ", ".join(RUNTIME_TOOLS))
    args = parser.parse_args()
    if args.output.exists():
        parser.error("output already exists; preserve earlier observations")
    if args.guacd_pid is not None and (platform.system() != "Linux" or args.guacd_pid <= 0):
        parser.error("--guacd-pid requires Linux and a positive process ID")
    overrides = {}
    for value in args.tool:
        name, separator, path = value.partition("=")
        if not separator or name not in TOOLS or not path or name in overrides:
            parser.error("--tool requires one NAME=PATH per known tool")
        overrides[name] = path
    runtime_tools = {}
    if args.tool_pid and platform.system() != "Linux":
        parser.error("--tool-pid requires Linux")
    for value in args.tool_pid:
        name, _, pid_text = value.partition("=")
        try:
            pid = int(pid_text)
        except ValueError:
            pid = 0
        if name not in RUNTIME_TOOLS or pid <= 0 or pid in runtime_tools:
            parser.error("--tool-pid requires a supported NAME and a distinct positive PID")
        runtime_tools[pid] = name
    packages = NativePackages()
    result = {"schema": 1, "observedUTC": datetime.now(timezone.utc).isoformat(), "system": platform.system(),
              "architecture": platform.machine(), "tools": {}, "guacdProcess": {"state": "not_observed"},
              "scope": "Local native inventory only; not a vulnerability verdict, license approval or complete deployment SBOM. Does not change services or install tools."}
    for name, arguments in TOOLS.items():
        selected = overrides.get(name) or shutil.which(name)
        if not selected:
            result["tools"][name] = {"state": "not_found"}
            continue
        try:
            identity = file_identity(selected)
            version = command([identity["path"], *arguments])
            if file_identity(selected) != identity:
                raise RuntimeError("Tool changed during its version probe")
            result["tools"][name] = {"state": "recorded", "file": identity,
                                      "versionProbe": version,
                                      "package": packages.lookup(Path(identity["path"]))}
        except (OSError, RuntimeError, ValueError) as error:
            result["tools"][name] = {"state": "unavailable", "error": str(error)}
    if runtime_tools:
        processes = []
        for pid, name in runtime_tools.items():
            try:
                process = observe_native_tool(name, pid, packages)
            except (OSError, RuntimeError, ValueError) as error:
                parser.exit(1, f"Native process inventory not written: {error}\n")
            selected = result["tools"][name]
            process["versionToolMatchesExecutable"] = selected.get("file") == process["file"]
            if process["versionToolMatchesExecutable"]:
                process["versionProbe"] = selected["versionProbe"]
            processes.append(process)
        result["runtimeProcesses"] = processes
    if args.guacd_pid is not None:
        try:
            result["guacdProcess"] = observe_guacd(args.guacd_pid, packages)
        except (OSError, RuntimeError, ValueError) as error:
            parser.exit(1, f"Native process inventory not written: {error}\n")
        selected = result["tools"]["guacd"].get("file")
        process = result["guacdProcess"]
        executable = next((item.get("file") for item in process["mappedFiles"]
                           if item["path"] == process["executable"] and item["state"] == "recorded"), None)
        matches = bool(selected and executable and selected == executable)
        process["versionToolMatchesExecutable"] = matches
        process["versionProbe"] = result["tools"]["guacd"]["versionProbe"] if matches else {
            "state": "not_observed", "reason": "PATH/selected guacd tool does not match this process image"}
    # Exclusive creation also closes the race after the initial usability check.
    fd = os.open(args.output, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as output:
        json.dump(result, output, indent=2)
        output.write("\n")
    print(f"Native component observation saved: {args.output}")


if __name__ == "__main__":
    main()
