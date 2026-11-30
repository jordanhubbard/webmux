#!/usr/bin/env python3
"""Create an isolated qualification overlay for a pre-consumption native race.

Does not edit product source or start a provider. Build with the emitted overlay
and use qualify-native-task-restart.py --goal --refresh-race. Original deadlines
and production assertions stay unchanged; the only hook coordinates one source
revision immediately before the second consumption check.
"""

import argparse
import hashlib
import json
import subprocess
from pathlib import Path

HOOK = """\t// QUALIFICATION OVERLAY ONLY: one owned native source-revision barrier.
\tif base := os.Getenv("WM_REFRESH_FAULT_ROOT"); base != "" && action.Task != nil && action.Task.NativeGoal != nil {
\t if f,e := os.OpenFile(base+"/refresh-preflight-ready",os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600); e == nil {
\t  _,_ = f.WriteString(action.ID); _ = f.Close()
\t  for {if _,e:=os.Stat(base+"/refresh-source-updated");e==nil{break};select{case <-ctx.Done():return preparedAction{},ctx.Err();case <-time.After(5*time.Millisecond):}}
\t }
\t}
"""


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument(
        "--old-broker-ref",
        help="Explicit retained Git ref for the original negative control",
    )
    args = parser.parse_args()
    repo = args.repo.resolve(strict=True)
    output = args.output.resolve()
    source = repo / "webmux/server/internal/recovery/wait.go"
    text = source.read_text()
    needle = "\tfresh, err := freshAutomaticTask(ctx, current, action, key)"
    if text.count(needle) != 1:
        parser.error("unknown source: expected exactly one final task recheck")
    output.mkdir(mode=0o700, parents=True, exist_ok=False)
    controlled = output / "wait.go"
    controlled.write_text(text.replace(needle, HOOK + needle))
    replacements = {str(source): str(controlled)}
    if args.old_broker_ref:
        original = output / "original-recovery-control.go"
        original.write_bytes(
            subprocess.check_output(
                [
                    "git",
                    "show",
                    args.old_broker_ref
                    + ":webmux/server/internal/session/recovery_control.go",
                ],
                cwd=repo,
            )
        )
        replacements[
            str(repo / "webmux/server/internal/session/recovery_control.go")
        ] = str(original)
    overlay = output / "overlay.json"
    overlay.write_text(json.dumps({"Replace": replacements}, indent=2) + "\n")
    receipt = {
        "head": subprocess.check_output(
            ["git", "rev-parse", "HEAD"], cwd=repo, text=True
        ).strip(),
        "sourceSHA256": hashlib.sha256(source.read_bytes()).hexdigest(),
        "controlledSHA256": hashlib.sha256(controlled.read_bytes()).hexdigest(),
        "oldBrokerRef": args.old_broker_ref,
        "overlay": str(overlay),
        "scope": "Qualification timing only; does not change product source, checks, authority or deadlines. Native account/model work requires the separate explicit harness invocation.",
    }
    (output / "receipt.json").write_text(json.dumps(receipt, indent=2) + "\n")
    print(json.dumps(receipt))


if __name__ == "__main__":
    main()
