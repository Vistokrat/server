"""Exercise the local APK handoff without Docker, Flutter or real certificates."""
from pathlib import Path
import io
import subprocess
import tempfile
import unittest
from unittest.mock import patch

if __package__ and "." in __package__:
    from .. import lab_check
else:
    import lab_check


class CliErrors(unittest.TestCase):
    def test_child_failure_and_timeout_hide_command_arguments(self):
        argv = ["dart", "-DPREF_ONLINE_ROOT=fixture-certificate", "check_client.dart"]
        for error, detail in (
            (subprocess.CalledProcessError(9, argv), "exit 9"),
            (subprocess.TimeoutExpired(argv, 30), "30 s"),
        ):
            with self.subTest(error=type(error).__name__), \
                    patch.object(lab_check, "main", side_effect=error), \
                    patch("sys.stderr", new_callable=io.StringIO) as stderr:
                self.assertEqual(lab_check.cli(), 1)
                self.assertIn("dart", stderr.getvalue())
                self.assertIn(detail, stderr.getvalue())
                self.assertNotIn("PREF_ONLINE_ROOT", stderr.getvalue())
                self.assertNotIn("fixture-certificate", stderr.getvalue())


class ApkBuild(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory(prefix="lab-test-", dir=lab_check.HERE)
        self.addCleanup(work.cleanup)
        base = Path(work.name)
        self.server = base / "server"
        self.server.mkdir()
        self.runtime = self.server / ".runtime"
        self.builder = base / "mobile/tool/build_local.py"
        self.builder.parent.mkdir(parents=True)
        self.builder.write_text(
            "from pathlib import Path\n"
            "import json, sys\n"
            "assert sys.argv[1] == '--config'\n"
            "config = Path(sys.argv[2])\n"
            "assert config.parent.parent == Path(__file__).parents[2] / 'server/.runtime'\n"
            "assert json.loads(config.read_text()) == {'PREF_ONLINE_ROOT': 'fixture'}\n",
            encoding="utf-8")
        here = patch.object(lab_check, "HERE", self.server)
        here.start()
        self.addCleanup(here.stop)

    def test_build_and_failed_build_clean_only_their_own_directory(self):
        lab_check.build_apk("fixture")
        self.assertEqual(list(self.runtime.iterdir()), [])
        other = self.runtime / "keep"
        other.touch()
        with self.builder.open("a", encoding="utf-8") as script:
            script.write("sys.exit(9)\n")
        with self.assertRaises(subprocess.CalledProcessError) as failure:
            lab_check.build_apk("fixture")
        self.assertEqual(failure.exception.returncode, 9)
        self.assertEqual(list(self.runtime.iterdir()), [other])

    def test_refuse_redirect_before_starting_builder(self):
        target = self.server / "elsewhere"
        target.mkdir()
        try:
            self.runtime.symlink_to(target, target_is_directory=True)
        except OSError as error:
            if getattr(error, "winerror", None) != 1314:
                raise
            # Windows may prohibit symlink creation. Simulate a junction resolution.
            self.runtime.mkdir()
            redirected = patch.object(Path, "resolve", return_value=target)
            redirected.start()
            self.addCleanup(redirected.stop)
        with patch.object(subprocess, "run") as run:
            with self.assertRaisesRegex(RuntimeError, "redirected"):
                lab_check.build_apk("fixture")
            run.assert_not_called()
        self.assertEqual(list(target.iterdir()), [])
