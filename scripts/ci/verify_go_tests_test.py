import unittest

from verify_go_tests import verify


class ExecutionGuardTest(unittest.TestCase):
    def events(self, *actions):
        return [{"Package": "module/pkg", "Test": "TestRequired", "Action": action}
                for action in actions]

    def test_passes_including_repetitions(self):
        self.assertIn("PASS", verify(self.events("run", "pass") * 3,
                                     ["module/pkg:TestRequired"], 3))

    def test_rejects_missing_skipped_failed_incomplete_and_wrong_package(self):
        for events in [[], self.events("run", "skip"), self.events("run", "fail"),
                       self.events("run"), self.events("pass"),
                       [{"Package": "other/pkg", "Test": "TestRequired", "Action": action}
                        for action in ["run", "pass"]],
                       self.events("run", "pass") + [{"Package": "module/pkg", "Action": "fail"}]]:
            with self.subTest(events=events), self.assertRaises(ValueError):
                verify(events, ["module/pkg:TestRequired"], 1)

    def test_rejects_missing_repetition_and_skipped_child(self):
        with self.assertRaises(ValueError):
            verify(self.events("run", "pass"), ["module/pkg:TestRequired"], 3)
        with self.assertRaises(ValueError):
            verify(self.events("run", "pass") + [
                {"Package": "module/pkg", "Test": "TestRequired/child", "Action": "skip"}
            ], ["module/pkg:TestRequired"], 1)
