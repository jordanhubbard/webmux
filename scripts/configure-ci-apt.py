#!/usr/bin/env python3
"""Select signed official Ubuntu sources for ephemeral CI provisioning."""
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
import argparse
import math
import subprocess
import os
import re
import sys
import tempfile
from urllib.parse import urlsplit


DEFAULT_MIRROR = "azure.archive.ubuntu.com"
MIRRORS = (DEFAULT_MIRROR, "archive.ubuntu.com")
USB_KERNEL = re.compile(r"[0-9]+\.[0-9]+\.[0-9]+-[0-9]+-generic")


def ubuntu_uri(value, mirror=DEFAULT_MIRROR):
    if mirror not in MIRRORS:
        raise ValueError("Unsupported Ubuntu mirror")
    mirrors = {
        "mirror+file:/etc/apt/apt-mirrors.txt": f"https://{mirror}/ubuntu/",
        "mirror+file:/etc/apt/apt-mirrors-security.txt": f"https://{mirror}/ubuntu/",
    }
    if value in mirrors:
        return mirrors[value]
    u = urlsplit(value)
    hosts = {"archive.ubuntu.com": "/ubuntu", "azure.archive.ubuntu.com": "/ubuntu",
             "security.ubuntu.com": "/ubuntu", "ports.ubuntu.com": "/ubuntu-ports"}
    if (u.scheme not in {"http", "https"} or u.netloc not in hosts
            or u.path.rstrip("/") != hosts[u.netloc] or u.query or u.fragment):
        return None
    # Default to the hosted Azure mirror; the kernel fixture may select a
    # substantially faster official archive after bounded HTTPS range probes.
    # Preserve each suite/keyring and keep ARM64 on its separate ports archive.
    host = "ports.ubuntu.com" if u.netloc == "ports.ubuntu.com" else mirror
    return f"https://{host}{hosts[u.netloc]}/"


def legacy_sources(text, mirror=DEFAULT_MIRROR):
    selected = []
    for line in text.splitlines():
        match = re.fullmatch(r"\s*(deb(?:-src)?)\s+(\[[^\]\r\n]*\]\s+)?(\S+)\s+(.+)", line)
        if match is None:
            continue
        kind, options, uri, suite = match.groups()
        chosen = ubuntu_uri(uri, mirror)
        if chosen:
            if re.search(r"(?:trusted|allow-insecure|allow-weak|allow-downgrade-to-insecure)\s*=\s*(?:yes|true|1)\b", options or "", re.I):
                raise ValueError("Ubuntu source disables signature verification")
            selected.append(f"{kind} {options or ''}{chosen} {suite}")
    return "\n".join(selected) + ("\n" if selected else "")


def deb822_sources(text, mirror=DEFAULT_MIRROR):
    selected = []
    for paragraph in re.split(r"\n\s*\n", text):
        fields, key = {}, None
        for line in paragraph.splitlines():
            if not line.strip() or line.lstrip().startswith("#"):
                continue
            if line.startswith((" ", "\t")) and key:
                fields[key][1].append(line)
            else:
                match = re.fullmatch(r"([A-Za-z][A-Za-z0-9-]*):\s*(.*)", line)
                if not match:
                    raise ValueError("Malformed deb822 source")
                key = match[1].lower()
                if key in fields:
                    raise ValueError("Duplicate deb822 field")
                fields[key] = (match[1], [match[2]])
        values = {k: " ".join(lines).strip() for k, (_, lines) in fields.items()}
        if not fields or values.get("enabled", "yes").lower() in {"no", "false", "0"}:
            continue
        uris = [chosen for uri in values.get("uris", "").split() if (chosen := ubuntu_uri(uri, mirror))]
        if not uris:
            continue
        if not values.get("types") or not set(values["types"].split()) <= {"deb", "deb-src"} or not values.get("suites"):
            raise ValueError("Incomplete Ubuntu deb822 source")
        if any(values.get(k, "no").lower() in {"yes", "true", "1"} for k in ("trusted", "allow-insecure", "allow-weak", "allow-downgrade-to-insecure")):
            raise ValueError("Ubuntu source disables signature verification")
        fields["uris"] = ("URIs", [" ".join(uris)])
        selected.append("\n".join(name + ": " + lines[0] + "".join("\n" + line for line in lines[1:]) for name, lines in fields.values()))
    return "\n\n".join(selected) + ("\n" if selected else "")


def network_settings(source_parts: Path) -> str:
    return ('Acquire::Retries "2";\nAcquire::http::Timeout "30";\nAcquire::https::Timeout "30";\nDpkg::Lock::Timeout "120";\nAPT::Update::Error-Mode "any";\n'
            f'Dir::Etc::sourcelist "-";\nDir::Etc::sourceparts "{source_parts}";\n')


def configure(root: Path, mirror=DEFAULT_MIRROR) -> None:
    if mirror not in MIRRORS:
        raise ValueError("Unsupported Ubuntu mirror")
    root = root.resolve()
    if any(character in str(root) for character in '\\"\r\n'):
        raise ValueError("Unsupported APT configuration path")
    if not root.is_dir():
        raise ValueError(f"APT configuration directory not found: {root}")
    sources = [root / "sources.list"]
    sources += sorted((root / "sources.list.d").glob("*.list"))
    sources += sorted((root / "sources.list.d").glob("*.sources"))
    legacy, modern = [], []
    for source in sources:
        if source.is_file():
            text = source.read_text()
            (modern if source.suffix == ".sources" else legacy).append(
                deb822_sources(text, mirror) if source.suffix == ".sources" else legacy_sources(text, mirror))
    if not any(legacy + modern):
        raise ValueError("No enabled official Ubuntu source found")
    private = root / "webmux-ci-sources"
    settings = root / "apt.conf.d" / "99-webmux-ci-network"
    for path in (private, private / "ubuntu.list", private / "ubuntu.sources", settings, settings.parent):
        if path.is_symlink():
            raise ValueError("Refusing symlink in private APT configuration")
    private.mkdir(exist_ok=True)
    if any(p.name not in {"ubuntu.list", "ubuntu.sources"} for p in private.iterdir()):
        raise ValueError("Unexpected file in private APT source directory")
    (private / "ubuntu.list").write_text("".join(legacy))
    (private / "ubuntu.sources").write_text("\n".join(modern))
    settings.parent.mkdir(exist_ok=True)
    settings.write_text(network_settings(private))


def probe_mirror(host, filename):
    """Measure a bounded range; these bytes are discarded and never trusted."""
    if host not in MIRRORS or not re.fullmatch(r"pool/main/l/linux/[A-Za-z0-9.+_-]+\.deb", filename):
        raise ValueError("Unsupported Ubuntu probe target")
    try:
        result = subprocess.run([
            "curl", "--disable", "--silent", "--show-error", "--fail",
            "--proto", "=https", "--connect-timeout", "2", "--max-time", "6",
            "--range", "0-1048575", "--max-filesize", "1048576",
            "--output", os.devnull, "--write-out", "%{http_code} %{size_download} %{time_total}",
            f"https://{host}/ubuntu/{filename}",
        ], capture_output=True, text=True, timeout=9)
        status, size, elapsed = result.stdout.split()
        size, elapsed = int(size), float(elapsed)
        # A timed-out partial range still measures a slow-but-live mirror. TLS,
        # HTTP errors, ignored ranges and oversized/non-finite samples do not.
        if result.returncode in (0, 28) and status == "206" and 65536 <= size <= 1048576 and math.isfinite(elapsed) and elapsed > 0:
            return size / elapsed
    except (OSError, ValueError, subprocess.TimeoutExpired):
        pass
    return 0.0


def select_mirror(kernel):
    # apt-cache reads metadata already authenticated by the preceding apt update.
    # Only this fixture's pinned kernel package may supply the probe filename.
    if not USB_KERNEL.fullmatch(kernel):
        raise ValueError("Unsupported USB fixture kernel")
    result = subprocess.run(["apt-cache", "show", "--no-all-versions", "linux-modules-extra-" + kernel],
                            capture_output=True, text=True, timeout=10, check=True)
    filenames = re.findall(r"^Filename: (.+)$", result.stdout, re.M)
    if len(result.stdout) > 65536 or len(filenames) != 1 or not re.fullmatch(r"pool/main/l/linux/[A-Za-z0-9.+_-]+\.deb", filenames[0]):
        raise ValueError("Pinned kernel package has no unique supported archive path")
    with ThreadPoolExecutor(max_workers=2) as pool:
        rates = dict(zip(MIRRORS, pool.map(lambda host: probe_mirror(host, filenames[0]), MIRRORS)))
    chosen = DEFAULT_MIRROR
    alternate = "archive.ubuntu.com"
    if rates[alternate] > 0 and rates[alternate] > 2 * rates[DEFAULT_MIRROR]:
        chosen = alternate
    # Log performance only. APT still authenticates new indexes and package hashes;
    # a fast/forged range sample cannot admit a package or disable TLS/signatures.
    print("Ubuntu HTTPS range probes (KiB/s): " + ", ".join(f"{host}={rate / 1024:.1f}" for host, rate in rates.items()))
    print("Selected official Ubuntu mirror: " + chosen)
    return chosen


def provision_usb_packages(root: Path, kernel: str) -> None:
    if not USB_KERNEL.fullmatch(kernel):
        raise ValueError("Unsupported USB fixture kernel")
    update = ["timeout", "--kill-after=5s", "45s", "apt-get", "update"]

    def refresh(mirror):
        configure(root, mirror)
        refreshed = subprocess.run(update)
        if refreshed.returncode != 0:
            print(f"Ubuntu index refresh failed on {mirror} (exit {refreshed.returncode})", flush=True)
        return refreshed.returncode == 0

    for configured in MIRRORS:
        if refresh(configured):
            break
    else:
        raise RuntimeError("USB fixture index refresh failed on both official Ubuntu mirrors")

    preferred = select_mirror(kernel)
    alternate = next(mirror for mirror in MIRRORS if mirror != preferred)
    packages = [
        "openssh-server", "qemu-system-x86", "qemu-utils", "busybox-static", "python3-venv", "build-essential",
        f"linux-image-{kernel}", f"linux-modules-extra-{kernel}", f"linux-tools-{kernel}", f"linux-headers-{kernel}",
    ]
    for mirror, budget in ((preferred, "75s"), (alternate, "300s")):
        if configured != mirror:
            configured = mirror
            if not refresh(mirror):
                continue
        # APT can accept a same-size cached archive without rehashing it. Use a
        # fresh root-owned directory so it verifies every acquired archive.
        with tempfile.TemporaryDirectory(prefix="webmux-usb-apt-", dir="/var/tmp") as archives:
            os.chmod(archives, 0o755)  # Allow the APT sandbox to traverse to partial/.
            apt = ["apt-get", "-o", f"Dir::Cache::archives={archives}"]
            install = ["install", "-y", "--no-install-recommends", *packages]
            print(f"Downloading and verifying USB fixture packages from {mirror} (budget {budget})", flush=True)
            downloaded = subprocess.run(["timeout", "--kill-after=5s", budget, *apt, "--download-only", *install])
            if downloaded.returncode != 0:
                print(f"Ubuntu package acquisition failed on {mirror} (exit {downloaded.returncode})", flush=True)
                continue
            # Only acquisition may be retried. Running dpkg twice after a
            # failed installation could conceal partial system changes.
            subprocess.run([*apt, "--no-download", *install], check=True)
            return
    raise RuntimeError("USB fixture package acquisition failed on both official Ubuntu mirrors")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", nargs="?", type=Path, default=Path("/etc/apt"))
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--probe-kernel", help="compare official AMD64 mirrors using an already authenticated package index")
    mode.add_argument("--provision-usb-kernel", help="acquire and install the pinned kernel and USB fixture dependencies")
    args = parser.parse_args()
    root = args.root
    system_apt = root.resolve() == Path("/etc/apt").resolve()
    if (system_apt or args.probe_kernel or args.provision_usb_kernel) and os.environ.get("GITHUB_ACTIONS") != "true":
        sys.exit("System APT configuration and mirror probes are restricted to ephemeral GitHub CI")
    if args.provision_usb_kernel is not None:
        if not system_apt:
            parser.error("USB fixture provisioning requires the system APT configuration")
        provision_usb_packages(root, args.provision_usb_kernel)
    else:
        configure(root, select_mirror(args.probe_kernel) if args.probe_kernel else DEFAULT_MIRROR)
        print("Selected signed Ubuntu HTTPS sources and bounded APT networking; original sources retained")
