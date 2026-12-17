#!/usr/bin/env python3
"""Run the native orchestration ledger's tests and write an exact-source receipt (#989).

Usage: python3 scripts/qualify-native-orchestration.py [--output receipt.json] [--no-race]

The ledger (docs/native-orchestration-ledger.json) names every essential workflow
and the native Go tests that qualify it. Each listed test must run and pass at the
current source; a skipped, missing or failed test fails the receipt. Gaps are
copied into the receipt unchanged so unsupported requirements stay visible.
"""
import argparse
import datetime
import json
import os
import re
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
LEDGER = os.path.join(ROOT, "docs", "native-orchestration-ledger.json")
TEST_NAME = re.compile(r"^Test[A-Za-z0-9_]+$")


def load_ledger(path=LEDGER):
    with open(path, encoding="utf-8") as f:
        return json.load(f)


def tests_by_package(ledger):
    packages = {}
    for workflow in ledger["workflows"]:
        for test in workflow["tests"]:
            if not TEST_NAME.match(test["name"]):
                raise ValueError("invalid test name: %r" % test["name"])
            packages.setdefault(test["package"], set()).add(test["name"])
    return {pkg: sorted(names) for pkg, names in sorted(packages.items())}


def parse_go_test_json(lines):
    """Return {test: action} for top-level tests from `go test -json` output."""
    outcomes = {}
    for line in lines:
        line = line.strip()
        if not line.startswith("{"):
            continue
        try:
            event = json.loads(line)
        except ValueError:
            continue
        test = event.get("Test")
        action = event.get("Action")
        if not test or "/" in test or action not in ("pass", "fail", "skip"):
            continue
        outcomes[test] = action
    return outcomes


def evaluate(ledger, outcomes):
    """Attach per-test outcomes to workflows; return (workflows, all_passed)."""
    results = []
    all_passed = True
    for workflow in ledger["workflows"]:
        tests = []
        for test in workflow["tests"]:
            outcome = outcomes.get((test["package"], test["name"]), "not-run")
            all_passed = all_passed and outcome == "pass"
            tests.append(dict(test, outcome=outcome))
        qualified = all(t["outcome"] == "pass" for t in tests)
        results.append(dict(workflow, tests=tests,
                            status="qualified-at-source" if qualified else "not-qualified"))
    return results, all_passed


def git(*args):
    return subprocess.run(["git", "-C", ROOT] + list(args), check=True,
                          capture_output=True, text=True).stdout.strip()


def run_package(server_dir, package, names, race):
    cmd = ["go", "test", "-count=1", "-json", "-run", "^(%s)$" % "|".join(names)]
    if race:
        cmd.append("-race")
    cmd.append(package)
    proc = subprocess.run(cmd, cwd=server_dir, capture_output=True, text=True)
    return cmd, proc.returncode, parse_go_test_json(proc.stdout.splitlines())


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--output", help="write the receipt here (default: stdout)")
    parser.add_argument("--no-race", action="store_true", help="omit -race")
    args = parser.parse_args(argv)

    ledger = load_ledger()
    server_dir = os.path.join(ROOT, ledger["goModule"])
    outcomes, runs = {}, []
    for package, names in tests_by_package(ledger).items():
        cmd, code, found = run_package(server_dir, package, names, not args.no_race)
        runs.append({"command": " ".join(cmd), "exitCode": code})
        for name in names:
            outcomes[(package, name)] = found.get(name, "not-run")

    workflows, passed = evaluate(ledger, outcomes)
    receipt = {
        "tracking": ledger["tracking"],
        "observedUTC": datetime.datetime.now(datetime.timezone.utc).isoformat(),
        "sourceHead": git("rev-parse", "HEAD"),
        "sourceClean": git("status", "--porcelain") == "",
        "goVersion": subprocess.run(["go", "version"], cwd=server_dir, capture_output=True,
                                    text=True).stdout.strip(),
        "platform": sys.platform,
        "race": not args.no_race,
        "runs": runs,
        "passed": passed,
        "workflows": workflows,
        "openGaps": ledger["gaps"],
        "realAgentAdoption": False,
        "retiredLauncherUsed": False,
    }
    text = json.dumps(receipt, indent=2) + "\n"
    if args.output:
        with open(args.output, "w", encoding="utf-8") as f:
            f.write(text)
    else:
        sys.stdout.write(text)
    return 0 if passed else 1


if __name__ == "__main__":
    sys.exit(main())
