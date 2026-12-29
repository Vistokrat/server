"""Exercise the actual Go implementation and a wrong tie policy."""
from pathlib import Path
import subprocess
import tempfile
import unittest

CHECKS = Path(__file__).resolve().parent
TABLE = CHECKS.parent / "cmd" / "table"


def native_suite(path):
    return subprocess.run(
        ["go", "test", "-count=1", "-v", "majority.go", "majority_test.go"],
        cwd=path, text=True, capture_output=True, timeout=90, check=True,
    )


class MajorityTests(unittest.TestCase):
    def test_strict_majority(self):
        suite = native_suite(TABLE)
        self.assertIn("--- PASS: TestPauseMajority", suite.stdout)
        self.assertIn("--- PASS: TestPauseMajority/tie_refused", suite.stdout)

    def test_native_suite_detects_wrong_tie_policy(self):
        with tempfile.TemporaryDirectory(prefix=".majority-", dir=CHECKS) as tmp:
            path = Path(tmp)
            code = (TABLE / "majority.go").read_text()
            self.assertEqual(code.count("> y"), 1)
            (path / "majority.go").write_text(code.replace("> y", ">= y"))
            (path / "majority_test.go").write_bytes((TABLE / "majority_test.go").read_bytes())
            with self.assertRaises(subprocess.CalledProcessError) as failed:
                native_suite(path)
            self.assertIn("a tied vote started a pause", failed.exception.stdout)
