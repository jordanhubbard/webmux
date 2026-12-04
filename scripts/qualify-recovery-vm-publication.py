#!/usr/bin/env python3
"""Qualify owned recovery cache publication across an unclean Linux guest stop.

Uses an explicitly selected readable x86_64 kernel and static BusyBox. Builds a
private test-only Go overlay, creates a fresh ext4 disk, kills only its own QEMU
after acknowledgement, then verifies with a fresh guest. No network, accounts,
installed services or existing VM disks are used. The host remains powered: this
is not host/storage power-loss, actual provider, Windows or release acceptance.
"""

import argparse
import hashlib
import json
import os
import platform
import selectors
import shutil
import subprocess
import sys
import time
from pathlib import Path

HELPER = r"""package recovery

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestOwnedVMCheckpointPublication(t *testing.T) {
	stage := os.Getenv("WM_VM_PHASE")
	if stage == "" {
		t.Skip("owned VM qualifier only")
	}
	const worker = "vm-owned-worker"
	if stage == "write" {
		if err := InitializeHostState(testHostSession, testHostKey, true); err != nil {
			t.Fatal(err)
		}
		state, err := updateHostState(testHostSession, testHostKey, false, func(s *HostState) error {
			s.Control = &Event{Kind: "control", Mode: "waiting", Instance: worker}
			checkpoint := sealTaskCheckpoint(&TaskCheckpoint{Provider: "codex", NativeSessionID: testHostSession, TaskID: "owned-vm-cache-fixture", Scope: "turn", Status: "in-progress", SourceFile: "/data/fixture-journal", SourceBytes: 128, SourceModified: 1, SourceDigest: strings.Repeat("a", 64), BoundaryOffset: 64, Sequence: 1}, testHostKey)
			s.Task = checkpoint
			s.TaskCheckpoint = checkpoint.Clone()
			s.TaskHistory = checkpoint.Clone()
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		request := RPCRequest{Protocol: 1, SessionID: testHostSession, Key: testHostKey, Operation: "action", Action: &RecoveryAction{ID: testActionID, Instance: worker, Revision: state.Revision, Kind: "shell"}}
		prepared, err := acceptWaitingAction(request, testHostSession, testHostKey, worker, preflightAction)
		if err != nil || prepared.Kind != "shell" {
			t.Fatalf("publication: %v", err)
		}
		fmt.Println("WEBMUX_VM_COMMITTED")
		time.Sleep(time.Hour)
		t.Fatal("host did not stop owned guest")
	} else if stage == "verify" {
		state, err := updateHostState(testHostSession, testHostKey, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(state.Consumed) != 1 || state.Consumed[0] != testActionID || state.Control.Mode != "consumed" {
			t.Fatal("consumed state lost on guest restart")
		}
		for _, checkpoint := range []*TaskCheckpoint{state.Task, state.TaskCheckpoint, state.TaskHistory} {
			if checkpoint == nil || checkpoint.TaskID != "owned-vm-cache-fixture" || checkpoint.SourceDigest != strings.Repeat("a", 64) || !authenticTaskCheckpoint(checkpoint, testHostKey) {
				t.Fatal("authenticated task/history fixture lost on guest restart")
			}
		}
		called := false
		request := RPCRequest{Protocol: 1, SessionID: testHostSession, Key: testHostKey, Operation: "action", Action: &RecoveryAction{ID: testActionID, Instance: worker, Revision: state.Revision, Kind: "shell"}}
		_, err = acceptWaitingAction(request, testHostSession, testHostKey, worker, func(HostState, RecoveryAction) (preparedAction, error) {
			called = true
			return preparedAction{Kind: "shell"}, nil
		})
		if err == nil || called {
			t.Fatal("duplicate reached preflight after guest restart")
		}
		fmt.Println("WEBMUX_VM_VERIFIED")
	} else {
		t.Fatal("unknown owned VM stage")
	}
}
"""

INIT = r"""#!/bin/busybox sh
/bin/busybox --install -s /bin
mount -t proc proc /proc
mount -t sysfs sysfs /sys
mount -t devtmpfs devtmpfs /dev
for option in $(cat /proc/cmdline); do
 case "$option" in wmphase=*) export WM_VM_PHASE=${option#wmphase=};; esac
done
export WEBMUX_RECOVERY_CACHE_HOME=/data/fresh/nested/cache
export HOME=/data/home
export TMPDIR=/tmp
export GOMAXPROCS=1
mkdir -p /data /tmp
mount -t ext4 /dev/vda /data || { echo WEBMUX_VM_MOUNT_FAILED; poweroff -f; }
/recovery.test -test.v -test.run '^TestOwnedVMCheckpointPublication$' -test.count=1
echo WEBMUX_VM_TEST_EXIT=$?
poweroff -f
"""


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def guest(out, common, stage, marker, kill):
    command = common + [
        "-append",
        "console=ttyS0 panic=-1 rdinit=/init wmphase=" + stage,
    ]
    process = subprocess.Popen(
        command, stdout=subprocess.PIPE, stderr=subprocess.STDOUT
    )
    selector = selectors.DefaultSelector()
    selector.register(process.stdout, selectors.EVENT_READ)
    data = b""
    started = time.monotonic()
    ready = False
    try:
        while time.monotonic() - started < 40:
            for key, _ in selector.select(0.2):
                data += key.fileobj.read1(65536)
            if marker.encode() in data:
                ready = True
                if kill:
                    process.kill()
                    break
            if process.poll() is not None:
                break
        if process.poll() is None:
            process.kill()
        process.wait(timeout=10)
    finally:
        if process.poll() is None:
            process.kill()
            process.wait(timeout=10)
        selector.close()
        data += process.stdout.read()
        process.stdout.close()
        (out / (stage + ".log")).write_bytes(data)
    log = out / (stage + ".log")
    row = {
        "stage": stage,
        "markerObserved": ready,
        "exit": process.returncode,
        "elapsed": time.monotonic() - started,
        "logSHA256": digest(log),
        "pid": process.pid,
        "terminal": process.poll() is not None,
    }
    print(json.dumps(row), flush=True)
    return row, data


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--kernel", type=Path, required=True)
    parser.add_argument("--go", type=Path, required=True)
    parser.add_argument("--busybox", type=Path, default=Path("/bin/busybox"))
    args = parser.parse_args()
    if (
        sys.platform != "linux"
        or platform.machine() not in ("x86_64", "amd64")
        or not os.access("/dev/kvm", os.R_OK | os.W_OK)
    ):
        parser.error("requires an x86_64 Linux host with accessible KVM")
    commands = {
        name: shutil.which(name) for name in ["qemu-system-x86_64", "cpio", "mkfs.ext4"]
    }
    if not all(commands.values()):
        parser.error("requires qemu-system-x86_64, cpio and mkfs.ext4")
    repo = args.repo.resolve(strict=True)
    kernel = args.kernel.resolve(strict=True)
    output = args.output.resolve()
    # -drive uses QEMU's comma-separated option grammar even without a shell.
    if "," in str(output):
        parser.error("output paths containing commas are unsupported")
    source = repo / "webmux/server/internal/recovery/owned_vm_publication_test.go"
    if source.exists():
        parser.error("refuses to replace a repository-owned VM test")
    output.mkdir(mode=0o700, parents=True, exist_ok=False)
    root = output / "root"
    for name in ["bin", "dev", "proc", "sys", "data", "tmp"]:
        (root / name).mkdir(parents=True)
    helper = output / "vm_publication_test.go"
    helper.write_text(HELPER)
    overlay = output / "overlay.json"
    overlay.write_text(json.dumps({"Replace": {str(source): str(helper)}}))
    shutil.copyfile(kernel, output / "kernel")
    shutil.copyfile(args.busybox, root / "bin/busybox")
    (root / "bin/busybox").chmod(0o700)
    (root / "init").write_text(INIT)
    (root / "init").chmod(0o700)
    result = {
        "scope": "Fresh x86_64 Linux guests with ext4; authenticated task/history fixture and consumed-intent persistence across owned QEMU SIGKILL. Host page cache remains powered. No host/storage power-loss, actual provider, other-platform or full912/release acceptance.",
        "sourceHead": subprocess.check_output(
            ["git", "rev-parse", "HEAD"], cwd=repo, text=True
        ).strip(),
        "kernelSHA256": digest(output / "kernel"),
        "helperSHA256": digest(helper),
        "harnessSHA256": digest(Path(__file__)),
        "cases": [],
        "passed": False,
    }
    try:
        env = os.environ.copy()
        env.update(CGO_ENABLED="0", GOOS="linux", GOARCH="amd64")
        with (output / "build.log").open("wb") as log:
            subprocess.run(
                [
                    str(args.go.resolve()),
                    "test",
                    "-c",
                    "-overlay=" + str(overlay),
                    "-o",
                    str(root / "recovery.test"),
                    "./internal/recovery",
                ],
                cwd=repo / "webmux/server",
                env=env,
                stdout=log,
                stderr=subprocess.STDOUT,
                check=True,
            )
        result["testBinarySHA256"] = digest(root / "recovery.test")
        names = ["."] + [
            str(path.relative_to(root)) for path in sorted(root.rglob("*"))
        ]
        with (output / "initrd").open("wb") as archive:
            subprocess.run(
                [commands["cpio"], "-o", "-H", "newc", "--quiet"],
                input=("\n".join(names) + "\n").encode(),
                cwd=root,
                stdout=archive,
                check=True,
            )
        image = output / "state.img"
        with image.open("xb") as file:
            file.truncate(64 << 20)
        subprocess.run([commands["mkfs.ext4"], "-q", "-F", str(image)], check=True)
        common = [
            commands["qemu-system-x86_64"],
            "-enable-kvm",
            "-machine",
            "q35",
            "-cpu",
            "host",
            "-smp",
            "1",
            "-m",
            "512",
            "-nodefaults",
            "-display",
            "none",
            "-serial",
            "stdio",
            "-monitor",
            "none",
            "-nic",
            "none",
            "-no-reboot",
            "-kernel",
            str(output / "kernel"),
            "-initrd",
            str(output / "initrd"),
            "-drive",
            "file=" + str(image) + ",if=virtio,format=raw,cache=writeback",
        ]
        for stage, marker, kill in [
            ("write", "WEBMUX_VM_COMMITTED", True),
            ("verify", "WEBMUX_VM_VERIFIED", False),
        ]:
            row, data = guest(output, common, stage, marker, kill)
            result["cases"].append(row)
            if not row["markerObserved"]:
                raise RuntimeError(stage + " did not reach required marker")
            if kill:
                assert row["exit"] == -9
            else:
                assert row["exit"] == 0 and b"WEBMUX_VM_TEST_EXIT=0" in data
        result["passed"] = True
    except Exception as error:
        result["error"] = type(error).__name__ + ": " + str(error)
        raise
    finally:
        (output / "result.json").write_text(json.dumps(result, indent=2) + "\n")


if __name__ == "__main__":
    main()
