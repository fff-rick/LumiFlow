#!/usr/bin/env python3
"""Disposable command replacements used only by regression_test.py."""

import json
import os
from pathlib import Path
import signal
import sys

command = Path(sys.argv[0]).name
scenario = os.environ.get("FAKE_SCENARIO", "success")
state = Path(os.environ["FAKE_STATE"])


def record(name):
    with (state / "commands.jsonl").open("a") as output:
        output.write(json.dumps({"command": name, "args": sys.argv[1:]}) + "\n")


if command == "git":
    assert sys.argv[1:] == ["rev-parse", "HEAD"]
    print("0123456789abcdef0123456789abcdef01234567")
elif command == "docker":
    assert sys.argv[1:6] == ["compose", "--env-file", "/dev/null", "-p", "lumiflow-g11-ci"]
    assert sys.argv[6:8] == ["-f", "acceptance/g02/compose.yaml"]
    operation = sys.argv[8]
    record(operation)
    print("fake dependency " + operation, flush=True)
    if (scenario == "startup_failure" and operation == "up") or (
            scenario == "cleanup_failure" and operation == "down"):
        print("injected " + scenario, file=sys.stderr)
        sys.exit(19)
elif command == "go":
    suite = "g02" if Path.cwd().name == "api" else "p6"
    record(suite)
    assert "-race" in sys.argv and "-json" in sys.argv
    assert ("-count=1" if suite == "g02" else "-count=3") in sys.argv
    assert os.environ["G02_MYSQL_TEST_DSN"].startswith("root@tcp(127.0.0.1:17365)/fluxfeed_g02?")
    assert os.environ["G02_REDIS_TEST_ADDR"] == "127.0.0.1:17385"
    assert os.environ["G02_KAFKA_TEST_ADDR"] == "127.0.0.1:19196"
    assert os.environ["P6_MYSQL_TEST_DSN"].startswith("root@tcp(127.0.0.1:17365)/?")
    assert os.environ["P6_KAFKA_TEST_BROKERS"] == "127.0.0.1:19196"
    if suite == "g02" and scenario == "terminate":
        (state / "waiting").touch()
        signal.pause()
    manifest = json.loads(Path(__file__).resolve().with_name("events.json").read_text())
    names = manifest[suite]
    if suite == "g02" and scenario == "missing":
        names = names[:-1]
    rounds = 2 if scenario == "short_p6" else 3
    for _ in range(1 if suite == "g02" else rounds):
        for name in names:
            package, test = name.split(":", 1)
            for action in ["run", "skip" if suite == "g02" and scenario == "skip" else "pass"]:
                print(json.dumps({"Package": package, "Test": test, "Action": action}))
    print("injected diagnostic for " + suite, file=sys.stderr)
    if suite == "g02" and scenario == "go_failure":
        # A nonzero Go exit must fail even if all emitted events say pass.
        sys.exit(17)
else:
    raise AssertionError(command)
