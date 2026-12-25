"""Checks the native orchestration ledger and its qualification runner (#989)."""
import importlib.util
import json
import os
import re
import tempfile
import unittest
from unittest import mock

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
SPEC = importlib.util.spec_from_file_location(
    "qualify_native_orchestration",
    os.path.join(ROOT, "scripts", "qualify-native-orchestration.py"))
qno = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(qno)

LEDGER = qno.load_ledger()
SERVER = os.path.join(ROOT, LEDGER["goModule"])
DOC = os.path.join(ROOT, "docs", "native-orchestration.md")


def has_test(entry):
    path = os.path.join(SERVER, entry["file"])
    with open(path, encoding="utf-8") as f:
        return re.search(r"^func %s\(t \*testing\.T\)" % re.escape(entry["name"]),
                         f.read(), re.MULTILINE) is not None


class LedgerTest(unittest.TestCase):
    def test_ids_are_unique(self):
        ids = [w["id"] for w in LEDGER["workflows"]] + [g["id"] for g in LEDGER["gaps"]]
        self.assertEqual(len(ids), len(set(ids)))

    def test_every_workflow_names_existing_native_tests(self):
        for workflow in LEDGER["workflows"]:
            self.assertTrue(workflow["tests"], workflow["id"])
            self.assertTrue(workflow["scope"], workflow["id"])
            for test in workflow["tests"]:
                pkg_dir = os.path.dirname(test["file"])
                self.assertEqual(test["package"], "./" + pkg_dir, test)
                self.assertTrue(has_test(test), test)

    def test_gaps_stay_visible_with_authority_and_behavior(self):
        required = {"#895", "#664", "#682", "#848"}
        tracked = set()
        for gap in LEDGER["gaps"]:
            for key in ("requirement", "authority", "behavior", "openAcceptance"):
                self.assertTrue(gap[key].strip(), (gap["id"], key))
            self.assertTrue(gap["tracking"], gap["id"])
            for issue in gap["tracking"]:
                self.assertRegex(issue, r"^#\d+$")
            tracked.update(gap["tracking"])
            for control in gap["controls"]:
                self.assertTrue(has_test(control), control)
        self.assertTrue(required <= tracked, required - tracked)

    def test_product_features_are_not_claimed(self):
        ids = {g["id"] for g in LEDGER["gaps"]}
        for feature in ("decision-review-aggregation", "full-text-shared-recall",
                        "semantic-busy-typing-guards", "attention-escalation",
                        "standing-orders", "normalized-cost-telemetry",
                        "automatic-completion-propagation", "native-agent-adoption-matrix",
                        "handoff-execution-publication", "host-reboot-task-recovery",
                        "mac-authenticated-joins"):
            self.assertIn(feature, ids)

    def test_documentation_links_ledger_and_every_entry(self):
        with open(DOC, encoding="utf-8") as f:
            doc = f.read()
        self.assertIn("native-orchestration-ledger.json", doc)
        for entry in LEDGER["workflows"] + LEDGER["gaps"]:
            self.assertIn("`%s`" % entry["id"], doc, entry["id"])


class RunnerTest(unittest.TestCase):
    def test_parse_keeps_top_level_outcomes_only(self):
        lines = [
            "not json",
            json.dumps({"Action": "run", "Test": "TestA"}),
            json.dumps({"Action": "pass", "Test": "TestA/sub"}),
            json.dumps({"Action": "fail", "Test": "TestA"}),
            json.dumps({"Action": "skip", "Test": "TestB"}),
            json.dumps({"Action": "pass", "Test": "TestC"}),
            json.dumps({"Action": "pass"}),
            "{broken",
        ]
        self.assertEqual(qno.parse_go_test_json(lines),
                         {"TestA": "fail", "TestB": "skip", "TestC": "pass"})

    def test_grouping_covers_every_listed_test(self):
        groups = qno.tests_by_package(LEDGER)
        listed = {(t["package"], t["name"]) for w in LEDGER["workflows"] for t in w["tests"]}
        grouped = {(p, n) for p, names in groups.items() for n in names}
        self.assertEqual(listed, grouped)

    def test_grouping_rejects_unsafe_names(self):
        bad = {"workflows": [{"tests": [{"package": "./x", "name": "TestA)|.*"}]}]}
        with self.assertRaises(ValueError):
            qno.tests_by_package(bad)

    def test_skip_missing_or_failure_disqualifies(self):
        ledger = {"workflows": [
            {"id": "a", "tests": [{"package": "./p", "name": "TestA"}]},
            {"id": "b", "tests": [{"package": "./p", "name": "TestB"},
                                  {"package": "./p", "name": "TestC"}]},
        ]}
        workflows, passed = qno.evaluate(ledger, {("./p", "TestA"): "pass",
                                                  ("./p", "TestB"): "skip"})
        self.assertFalse(passed)
        self.assertEqual([w["status"] for w in workflows],
                         ["qualified-at-source", "not-qualified"])
        self.assertEqual(workflows[1]["tests"][1]["outcome"], "not-run")
        _, passed = qno.evaluate(ledger, {("./p", n): "pass" for n in ("TestA", "TestB", "TestC")})
        self.assertTrue(passed)

    def _main(self, outcome, extra):
        def fake_run(server_dir, package, names, race):
            self.assertTrue(race)
            return ["go", "test", package], 0, {n: outcome(n) for n in names}

        with tempfile.TemporaryDirectory() as tmp, \
                mock.patch.object(qno, "run_package", side_effect=fake_run), \
                mock.patch.object(qno, "git", side_effect=["abc123", ""]), \
                mock.patch.object(qno.subprocess, "run",
                                  return_value=mock.Mock(stdout="go version test\n")):
            out = os.path.join(tmp, "receipt.json")
            code = qno.main(["--output", out] + extra)
            with open(out, encoding="utf-8") as f:
                return code, json.load(f)

    def test_main_writes_exact_source_receipt(self):
        code, receipt = self._main(lambda n: "pass", [])
        self.assertEqual(code, 0)
        self.assertTrue(receipt["passed"])
        self.assertEqual(receipt["sourceHead"], "abc123")
        self.assertTrue(receipt["sourceClean"])
        self.assertFalse(receipt["realAgentAdoption"])
        self.assertEqual(receipt["openGaps"], LEDGER["gaps"])
        self.assertEqual(len(receipt["runs"]), len(qno.tests_by_package(LEDGER)))

    def test_main_fails_when_a_listed_test_is_absent(self):
        missing = LEDGER["workflows"][0]["tests"][0]["name"]
        code, receipt = self._main(lambda n: None if n == missing else "pass", [])
        self.assertEqual(code, 1)
        self.assertFalse(receipt["passed"])
        self.assertEqual(receipt["workflows"][0]["status"], "not-qualified")


if __name__ == "__main__":
    unittest.main()
