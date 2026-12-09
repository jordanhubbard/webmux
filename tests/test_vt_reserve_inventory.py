import importlib.util
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location('reserve_result', ROOT / 'scripts/verify-vt-reserve-result.py')
RESULT = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(RESULT)


class RetainedInventory(unittest.TestCase):
    def inventory(self):
        # The aggregate fixture exercises admission only; it is not native VT
        # qualification. Production compares both complete native multisets.
        rows = [{'Action': 'pass', 'Test': 'original'}] * RESULT.ORIGINAL_PASSES
        rows += [{'Action': 'pass', 'Test': name} for name in RESULT.CLEANUP_TESTS for _ in range(10)]
        rows += [{'Action': 'skip', 'Test': name} for name in (
            'TestDepDiffVT', 'TestDepDiffResize', 'TestGhosttyParkedCursorJoinsLines') for _ in range(10)]
        return rows

    def test_original_plus_complete_owner_cleanup_inventory_passes(self):
        self.assertEqual(sum(RESULT.passing_inventory(self.inventory()).values()), 21930)

    def test_original_cohort_alone_cannot_qualify_current_main(self):
        rows = [r for r in self.inventory() if r['Test'] not in RESULT.CLEANUP_TESTS]
        with self.assertRaisesRegex(ValueError, 'inventory differs'):
            RESULT.passing_inventory(rows)

    def test_missing_cleanup_cannot_be_hidden_by_extra_original_pass(self):
        rows = self.inventory()
        rows[RESULT.ORIGINAL_PASSES] = {'Action': 'pass', 'Test': 'original'}
        with self.assertRaisesRegex(ValueError, 'inventory differs'):
            RESULT.passing_inventory(rows)

    def test_missing_original_extra_skip_and_failed_event_refuse(self):
        for change in ('missing original', 'extra skip', 'failed event'):
            with self.subTest(change=change):
                rows = self.inventory()
                if change == 'missing original':
                    rows.pop(0)
                else:
                    rows.append({'Action': 'skip' if change == 'extra skip' else 'fail', 'Test': 'original'})
                with self.assertRaisesRegex(ValueError, 'inventory differs'):
                    RESULT.passing_inventory(rows)


if __name__ == '__main__':
    unittest.main()
