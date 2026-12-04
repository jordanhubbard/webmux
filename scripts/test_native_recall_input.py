import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location(
    "native_qualification", Path(__file__).with_name("qualify-native-task-restart.py"))
qualification = importlib.util.module_from_spec(spec)
spec.loader.exec_module(qualification)


class NativeRecallInput(unittest.TestCase):
    def test_current_empty_editor_with_placeholder_is_ready(self):
        frame = qualification.native_editor_frame("old output\n› Suggestion\nhelp", 1, 2)
        self.assertTrue(frame["empty_cursor"])

    def test_historical_prompt_is_not_current_input_readiness(self):
        frame = qualification.native_editor_frame("› old question\nold answer\nstatus", 2, 2)
        self.assertFalse(frame["empty_cursor"])
        self.assertIsNone(qualification.native_editor_frame("starting\nstatus", 1, 2))

    def test_invalid_or_partial_frames_refuse(self):
        for screen, y, x in [(None, 0, 0), ("› ", -1, 2), ("› ", 1, 2),
                             ("› ", 0, 3), ("› ", True, 2), ("x" * 65537, 0, 2)]:
            self.assertIsNone(qualification.native_editor_frame(screen, y, x))

    def test_multiline_draft_is_separate_from_old_history(self):
        frame = qualification.native_editor_frame(
            "› old question\nold answer\n› exact first\nsecond line\nhelp", 3, 11)
        self.assertFalse(frame["empty_cursor"])
        self.assertEqual(frame["text"], "exact first\nsecond line")

    def test_partial_draft_cannot_look_empty_or_complete(self):
        frame = qualification.native_editor_frame("› fixed prompt prefix", 0, 21)
        self.assertFalse(frame["empty_cursor"])
        self.assertNotEqual("".join(frame["text"].split()), "fixedpromptprefixandsuffix")

    def test_native_prompt_gutter_and_supported_glyphs(self):
        for glyph in ["›", "❯"]:
            frame = qualification.native_editor_frame("  " + glyph + " placeholder", 0, 4)
            self.assertTrue(frame["empty_cursor"])

    def test_one_normal_bracketed_paste_targets_only_owned_pane(self):
        calls = []
        qualification.paste_native_recall_once(lambda *a, **k: calls.append((a, k)),
                                              "owned-pane", "fixed prompt")
        self.assertEqual([a[0] for a, _ in calls], ["set-buffer", "paste-buffer", "delete-buffer"])
        self.assertEqual(calls[0][0][-1], "fixed prompt")
        self.assertEqual(calls[1][0][1:3], ("-p", "-d"))
        self.assertEqual(calls[1][0][-2:], ("-t", "owned-pane"))
        self.assertEqual(calls[0][0][2], calls[1][0][4])
        self.assertFalse(any("Enter" in a for a, _ in calls))

    def test_uncertain_paste_never_retries_or_loses_original_error(self):
        calls = []
        original = RuntimeError("original paste result unknown")

        def tmux(*args, **kwargs):
            calls.append(args)
            if args[0] == "paste-buffer":
                raise original
            if args[0] == "delete-buffer":
                raise RuntimeError("cleanup failed")

        with self.assertRaises(RuntimeError) as caught:
            qualification.paste_native_recall_once(tmux, "owned-pane", "fixed prompt")
        self.assertIs(caught.exception, original)
        self.assertEqual(sum(a[0] == "paste-buffer" for a in calls), 1)
        self.assertFalse(any("Enter" in a for a in calls))


if __name__ == "__main__":
    unittest.main()
