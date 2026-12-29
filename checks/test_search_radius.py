"""Verify the live Go function and its rejection at the rating boundary."""
from pathlib import Path
import subprocess
import tempfile
import unittest

CHECKS = Path(__file__).resolve().parent
TABLE = CHECKS.parent / "cmd" / "table"


def run_go(path):
    return subprocess.run(
        ["go", "test", "-count=1", "-v", "search_radius.go", "search_radius_test.go"],
        cwd=path, text=True, capture_output=True, timeout=90, check=True,
    )


class SearchRadiusTests(unittest.TestCase):
    def test_radius(self):
        suite = run_go(TABLE)
        self.assertIn("--- PASS: TestSearchRadiusRejectsDistantRivals", suite.stdout)

    def test_refuse_strict_boundary(self):
        with tempfile.TemporaryDirectory(prefix=".radius-", dir=CHECKS) as tmp:
            path = Path(tmp)
            code = (TABLE / "search_radius.go").read_text()
            self.assertEqual(code.count("x <="), 1)
            (path / "search_radius.go").write_text(code.replace("x <=", "x <"))
            (path / "search_radius_test.go").write_bytes((TABLE / "search_radius_test.go").read_bytes())
            with self.assertRaises(subprocess.CalledProcessError) as failed:
                run_go(path)
            self.assertIn("difference 100 at 0s, got 0", failed.exception.stdout)
