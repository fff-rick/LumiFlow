import json
import os
from pathlib import Path
import shutil
import signal
import subprocess
import tempfile
import time
import unittest


class RegressionScriptTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="g11 script test ")
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        source = Path(__file__).parent
        (self.root / "scripts/ci").mkdir(parents=True)
        for name in ["regression.sh", "verify_go_tests.py", "cleanup.sh"]:
            shutil.copyfile(source / name, self.root / "scripts/ci" / name)
        for directory in ["FluxFeed/apps/api", "live-platform", "acceptance/g02", "bin"]:
            (self.root / directory).mkdir(parents=True)
        shutil.copyfile(source / "fixtures/command.py", self.root / "bin/command.py")
        shutil.copyfile(source / "fixtures/events.json", self.root / "bin/events.json")
        (self.root / "bin/command.py").chmod(0o755)
        for name in ["go", "docker", "git"]:
            (self.root / "bin" / name).symlink_to("command.py")
        self.private_env = self.root / ".env"
        self.private_env.write_text("exit 99 # must never be sourced\n")
        (self.root / "unrelated-resource").write_text("preserve me")
        self.env = {
            **os.environ, "PATH": str(self.root / "bin") + os.pathsep + os.environ["PATH"],
            "FAKE_STATE": str(self.root), "G02_MYSQL_PORT": "17365",
            "G02_REDIS_PORT": "17385", "G02_KAFKA_PORT": "19196",
            **{name: "stale-address" for name in ["G02_MYSQL_TEST_DSN", "G02_REDIS_TEST_ADDR",
                                                "G02_KAFKA_TEST_ADDR", "P6_MYSQL_TEST_DSN",
                                                "P6_KAFKA_TEST_BROKERS"]}}

    def start(self, scenario):
        process = subprocess.Popen(
            ["bash", "scripts/ci/regression.sh"], cwd=self.root,
            env={**self.env, "FAKE_SCENARIO": scenario},
            stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, start_new_session=True)
        self.addCleanup(self.stop, process)
        return process

    def stop(self, process):
        if process.poll() is None:
            os.killpg(process.pid, signal.SIGKILL)
        process.communicate(timeout=5)

    def run_script(self, scenario):
        process = self.start(scenario)
        output, _ = process.communicate(timeout=10)
        return process.returncode, output

    def commands(self):
        return [json.loads(line) for line in (self.root / "commands.jsonl").read_text().splitlines()]

    def report(self):
        reports = list((self.root / "acceptance/g11/reports").glob("run-*"))
        self.assertEqual(len(reports), 1)
        return reports[0]

    def assert_cleanup(self):
        commands = self.commands()
        self.assertEqual([row["command"] for row in commands[-3:]], ["ps", "logs", "down"])
        self.assertEqual(commands[-1]["args"][-3:], ["down", "--volumes", "--remove-orphans"])
        for name in ["source-sha.txt", "startup.log", "compose-ps.txt", "dependencies.log", "cleanup.log"]:
            self.assertTrue((self.report() / name).read_text().strip(), name)
        self.assertEqual(self.private_env.read_text(), "exit 99 # must never be sourced\n")
        self.assertEqual((self.root / "unrelated-resource").read_text(), "preserve me")

    def test_success_overrides_stale_addresses_and_preserves_logs(self):
        code, output = self.run_script("success")
        self.assertEqual(code, 0, output)
        self.assertIn("23 required tests x 1", output)
        self.assertIn("3 required tests x 3", output)
        for name in ["g02", "p6"]:
            for suffix in [".jsonl", ".stderr.log", "-verification.txt"]:
                self.assertTrue((self.report() / (name + suffix)).read_text().strip())
        self.assert_cleanup()

    def test_startup_failure_still_collects_logs_and_cleans(self):
        code, output = self.run_script("startup_failure")
        self.assertNotEqual(code, 0, output)
        self.assertNotIn("g02", [row["command"] for row in self.commands()])
        self.assertIn("injected startup_failure", (self.report() / "startup.log").read_text())
        self.assert_cleanup()

    def test_go_failure_continues_p6_and_preserves_nonzero_status(self):
        code, output = self.run_script("go_failure")
        self.assertNotEqual(code, 0, output)
        self.assertIn("p6", [row["command"] for row in self.commands()])
        self.assertIn("PASS:", (self.report() / "g02-verification.txt").read_text())
        self.assertIn("PASS:", (self.report() / "p6-verification.txt").read_text())
        self.assert_cleanup()

    def assert_rejected_successful_command(self, scenario):
        code, output = self.run_script(scenario)
        self.assertNotEqual(code, 0, output)
        self.assertIn("p6", [row["command"] for row in self.commands()])
        self.assert_cleanup()

    def test_zero_exit_cannot_hide_skip(self):
        self.assert_rejected_successful_command("skip")

    def test_zero_exit_cannot_hide_missing_test(self):
        self.assert_rejected_successful_command("missing")

    def test_zero_exit_cannot_hide_insufficient_p6_rounds(self):
        self.assert_rejected_successful_command("short_p6")

    def test_cleanup_failure_fails_an_otherwise_successful_run(self):
        code, output = self.run_script("cleanup_failure")
        self.assertNotEqual(code, 0, output)
        self.assertIn("3 required tests x 3", output)
        self.assertIn("injected cleanup_failure", (self.report() / "cleanup.log").read_text())
        self.assert_cleanup()

    def test_sigterm_collects_logs_and_cleans(self):
        process = self.start("terminate")
        deadline = time.monotonic() + 5
        while not (self.root / "waiting").exists() and process.poll() is None and time.monotonic() < deadline:
            time.sleep(0.01)
        self.assertTrue((self.root / "waiting").exists(), "fake Go did not reach the signal gate")
        os.killpg(process.pid, signal.SIGTERM)
        output, _ = process.communicate(timeout=10)
        self.assertEqual(process.returncode, 143, output)
        self.assert_cleanup()

    def test_new_run_does_not_overwrite_failed_evidence(self):
        code, _ = self.run_script("go_failure")
        self.assertNotEqual(code, 0)
        first = self.report()
        saved = {path.name: path.read_bytes() for path in first.iterdir()}
        code, output = self.run_script("success")
        self.assertEqual(code, 0, output)
        self.assertEqual(len(list(first.parent.glob("run-*"))), 2)
        self.assertEqual(saved, {path.name: path.read_bytes() for path in first.iterdir()})

    def run_fallback(self, scenario):
        existing = self.root / "acceptance/g11/reports/run-interrupted"
        existing.mkdir(parents=True)
        (existing / "g02.jsonl").write_text("incomplete evidence must survive")
        result = subprocess.run(
            ["bash", "scripts/ci/cleanup.sh"], cwd=self.root,
            env={**self.env, "FAKE_SCENARIO": scenario},
            capture_output=True, text=True, timeout=5)
        self.assertEqual([row["command"] for row in self.commands()], ["ps", "logs", "down"])
        self.assertEqual(self.commands()[-1]["args"][-3:], ["down", "--volumes", "--remove-orphans"])
        fallback = existing.parent / "fallback"
        for name in ["compose-ps.txt", "dependencies.log", "cleanup.log"]:
            self.assertTrue((fallback / name).read_text().strip())
        self.assertEqual((existing / "g02.jsonl").read_text(), "incomplete evidence must survive")
        return result

    def test_fallback_collects_evidence_before_removing_resources(self):
        result = self.run_fallback("success")
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_fallback_cleanup_failure_is_blocking_and_keeps_evidence(self):
        result = self.run_fallback("cleanup_failure")
        self.assertNotEqual(result.returncode, 0)
