"""Fail closed when a required Go test is missing, skipped or incomplete."""

import collections
import json
import sys


def verify(events, required, count):
    if count < 1 or not required:
        raise ValueError("a positive run count and a nonempty required-test manifest are required")
    runs = collections.Counter()
    passes = collections.Counter()
    for event in events:
        action = event.get("Action")
        key = (event.get("Package", ""), event.get("Test", ""))
        if action in {"fail", "skip"}:
            raise ValueError(f"{action}: {'/'.join(key)}")
        if key[1] and action == "run":
            runs[key] += 1
        if key[1] and action == "pass":
            passes[key] += 1
    if runs != passes:
        raise ValueError("started tests do not match completed tests")
    for name in required:
        # Include the package in the manifest so a same-named test cannot substitute.
        package, test = name.rsplit(":", 1)
        if passes[(package, test)] != count:
            raise ValueError(f"{name}: expected {count} passes, got {passes[(package, test)]}")
    return f"PASS: {len(required)} required tests x {count}; {sum(passes.values())} test passes; no skips"


if __name__ == "__main__":
    try:
        with open(sys.argv[1], encoding="utf-8") as source:
            events = [json.loads(line) for line in source if line.strip()]
        print(verify(events, sys.argv[3:], int(sys.argv[2])))
    except (ValueError, OSError) as error:
        sys.exit(str(error))
