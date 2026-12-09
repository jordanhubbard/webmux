"""Negative controls for accepting native conversation-only recall evidence."""

import copy
import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location(
    "native_restart", Path(__file__).with_name("qualify-native-task-restart.py")
)
native_restart = importlib.util.module_from_spec(spec)
spec.loader.exec_module(native_restart)


def record(kind, **payload):
    return {"type": kind, "payload": payload}


class RecallValidation(unittest.TestCase):
    def setUp(self):
        self.value = "private-example-recall"
        self.records = [
            record("event_msg", type="task_started", turn_id="owned-turn"),
            record("response_item", type="message", role="user", content=[
                {"type": "input_text", "text": "Recall the original value."}
            ]),
            record("response_item", type="message", role="assistant",
                   phase="final_answer", content=[
                       {"type": "output_text", "text": self.value}
                   ]),
            record("event_msg", type="task_complete", turn_id="owned-turn",
                   last_agent_message=self.value),
        ]

    def test_exact_answer(self):
        native_restart.validate_tool_free_recall(self.records, self.value)

    def test_prompt_echo_is_not_an_answer(self):
        self.records[2]["payload"]["role"] = "user"
        with self.assertRaises(AssertionError):
            native_restart.validate_tool_free_recall(self.records, self.value)

    def test_tool_or_unknown_execution_item_refused(self):
        for kind in ("custom_tool_call", "function_call", "function_call_output",
                     "custom_tool_call_output", "future_execution_item"):
            with self.subTest(kind=kind):
                records = copy.deepcopy(self.records)
                records.insert(2, record("response_item", type=kind))
                with self.assertRaises(AssertionError):
                    native_restart.validate_tool_free_recall(records, self.value)

    def test_wrong_answer_or_turn_or_incomplete_refused(self):
        for mutate in (
            lambda r: r[2]["payload"]["content"][0].update(text="wrong"),
            lambda r: r[-1]["payload"].update(turn_id="other-turn"),
            lambda r: r.pop(),
            lambda r: r.extend(copy.deepcopy(r)),
        ):
            records = copy.deepcopy(self.records)
            mutate(records)
            with self.assertRaises(AssertionError):
                native_restart.validate_tool_free_recall(records, self.value)

    def test_goal_completion_is_not_enclosing_turn_completion(self):
        records = [record("event_msg", type="task_started", turn_id="goal-turn")]
        self.assertFalse(native_restart.native_turn_settled(records))
        records.append(record("response_item", type="custom_tool_call_output",
                              output="goal complete"))
        self.assertFalse(native_restart.native_turn_settled(records))
        records.append(record("event_msg", type="task_complete", turn_id="goal-turn"))
        self.assertTrue(native_restart.native_turn_settled(records))
        records.append(record("event_msg", type="task_started", turn_id="recall-turn"))
        self.assertFalse(native_restart.native_turn_settled(records))
        # An older completion cannot satisfy a new active turn.
        records.append(record("event_msg", type="task_complete", turn_id="goal-turn"))
        self.assertFalse(native_restart.native_turn_settled(records))
        records.append(record("event_msg", type="task_complete", turn_id="recall-turn"))
        self.assertTrue(native_restart.native_turn_settled(records))


if __name__ == "__main__":
    unittest.main()
