import json
from pathlib import Path
import subprocess
import sys
import tempfile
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

    def test_rejects_unfinished_child_and_excess_passes(self):
        cases = [self.events("run", "pass") * 2,
                 self.events("run", "pass") + [
                     {"Package": "module/pkg", "Test": "TestRequired/child", "Action": "run"}]]
        for events in cases:
            with self.subTest(events=events), self.assertRaises(ValueError):
                verify(events, ["module/pkg:TestRequired"], 1)


class ExecutionGuardCLITest(unittest.TestCase):
    def invoke(self, payload, *arguments):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "events.jsonl"
            path.write_text(payload)
            return subprocess.run(
                [sys.executable, str(Path(__file__).with_name("verify_go_tests.py")),
                 str(path), *arguments], capture_output=True, text=True, timeout=5)

    def valid_payload(self):
        return "".join(json.dumps(event) + "\n" for event in [
            {"Package": "module/pkg", "Test": "TestRequired", "Action": action}
            for action in ["run", "pass"]])

    def test_cli_accepts_complete_events(self):
        result = self.invoke(self.valid_payload(), "1", "module/pkg:TestRequired")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("PASS:", result.stdout)

    def test_cli_rejects_empty_malformed_and_truncated_files(self):
        for payload in ["", "not-json\n", self.valid_payload() + '{"Action":',
                        json.dumps({"Package": "module/pkg", "Test": "TestRequired", "Action": "run"})]:
            with self.subTest(payload=payload):
                result = self.invoke(payload, "1", "module/pkg:TestRequired")
                self.assertNotEqual(result.returncode, 0)
                self.assertNotIn("PASS:", result.stdout)

    def test_cli_requires_positive_count_and_manifest(self):
        for arguments in [("0", "module/pkg:TestRequired"),
                          ("-1", "module/pkg:TestRequired"), ("1",)]:
            with self.subTest(arguments=arguments):
                result = self.invoke("", *arguments)
                self.assertNotEqual(result.returncode, 0)
                self.assertNotIn("PASS:", result.stdout)
