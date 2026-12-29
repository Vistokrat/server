"""Exercise the actual production pair and table calculation, including a sign mutation."""
from pathlib import Path
import subprocess
import tempfile
import unittest


TABLE = Path(__file__).resolve().parents[1] / "cmd" / "table"
FILES = ["rating_pair.go", "rating.go", "rating_test.go"]


def run_tests(folder):
    return subprocess.run(
        ["go", "test", "-count=1", "-v", *FILES], cwd=folder, timeout=90,
        capture_output=True, text=True, check=True,
    )


class RatingTests(unittest.TestCase):
    def test_native_results(self):
        result = run_tests(TABLE)
        for test in ("TestPairRating", "TestRatingChanges"):
            self.assertIn("--- PASS: " + test, result.stdout)
        self.assertNotIn("--- SKIP:", result.stdout)

    def test_refuse_inverted_difficulty(self):
        with tempfile.TemporaryDirectory(dir=Path(__file__).parent) as scratch:
            for name in FILES:
                code = (TABLE / name).read_text(encoding="utf-8")
                if name == "rating_pair.go":
                    self.assertEqual(code.count("return x +"), 1)
                    code = code.replace("return x +", "return -x +")
                (Path(scratch) / name).write_text(code, encoding="utf-8")
            with self.assertRaises(subprocess.CalledProcessError) as rejected:
                run_tests(scratch)
            self.assertIn("incorrect points", rejected.exception.stdout)
