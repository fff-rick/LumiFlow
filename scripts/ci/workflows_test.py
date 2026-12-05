"""Regression checks for this repository's root/prefix path filters and evidence policy."""

from pathlib import Path
import re
import unittest


WORKFLOWS = Path(__file__).resolve().parents[2] / ".github/workflows"
NAMES = {"live-platform", "fluxfeed", "frontend", "integration"}


class WorkflowTest(unittest.TestCase):
    def setUp(self):
        self.workflows = {name: (WORKFLOWS / f"{name}-ci.yml").read_text() for name in NAMES}

    def paths(self, name, event):
        # Scope this to the current flat lists; actionlint checks full YAML syntax.
        match = re.search(rf"^  {event}:\n((?: {{4,}}.*\n)+)", self.workflows[name], re.MULTILINE)
        self.assertIsNotNone(match, (name, event))
        self.assertIn("branches: [main]", match[1])
        paths = re.findall(r'^      - "([^"]+)"$', match[1], re.MULTILINE)
        self.assertTrue(paths, name)
        for pattern in paths:
            self.assertTrue(pattern == "*" or pattern.endswith("/**"), pattern)
            if pattern != "*":
                self.assertNotRegex(pattern[:-3], r"[*?!\[\]]")
        return paths

    def test_pr_and_push_filters_match_and_manual_execution_remains_available(self):
        for name in NAMES:
            with self.subTest(workflow=name):
                self.assertEqual(self.paths(name, "pull_request"), self.paths(name, "push"))
                self.assertIn("  workflow_dispatch:", self.workflows[name])

    def test_business_and_shared_path_matrix(self):
        cases = {
            "FluxFeed/apps/api/internal/interfaces/http/router/router.go": {"fluxfeed", "integration"},
            "FluxFeed/docs/http-api.md": {"fluxfeed", "frontend", "integration"},
            "frontend/next-app/lib/api.ts": {"frontend", "integration"},
            "live-platform/internal/gateway/server.go": {"live-platform", "integration"},
            "live-platform/docker-compose.integration.yml": {"live-platform", "integration"},
            "live-platform/doc/contracts/http-api-v1.md": {"live-platform", "frontend", "integration"},
            "Makefile": NAMES, ".env.example": NAMES, "README.md": NAMES,
            ".github/workflows/frontend-ci.yml": NAMES,
            "scripts/ci/fixtures/events.json": NAMES,
            "acceptance/g02/compose.yaml": NAMES,
            "docs/生产级差距评估与升级路线图.md": NAMES,
            "assets/example.svg": set(),
            "frontend/other-app/example.ts": set(),
        }
        filters = {name: self.paths(name, "pull_request") for name in NAMES}
        for path, expected in cases.items():
            with self.subTest(path=path):
                actual = {name for name, patterns in filters.items() if any(
                    ("/" not in path if pattern == "*" else path.startswith(pattern[:-2]))
                    for pattern in patterns)}
                self.assertEqual(actual, expected)

    def test_failures_are_blocking_and_evidence_and_cleanup_run_always(self):
        for text in self.workflows.values():
            self.assertNotIn("continue-on-error:", text)
        text = self.workflows["integration"]
        for name in ["Cleanup fallback after cancellation", "Preserve test events and dependency fault logs"]:
            block = text.split("      - name: " + name + "\n", 1)[1].split("\n      - ", 1)[0]
            self.assertIn("if: always()", block)
        self.assertIn("path: acceptance/g11/reports/", text)
        self.assertIn("if-no-files-found: error", text)
        self.assertIn("down --volumes --remove-orphans", text)
