import contextlib
import io
import sys
import tempfile
import textwrap
import unittest
from pathlib import Path

import run_tests

PASSING = """
    import unittest

    class FirstTest(unittest.TestCase):
        def test_one(self):
            pass

        def test_two(self):
            pass

    class SecondTest(unittest.TestCase):
        def test_three(self):
            pass
"""

FAILING = """
    import unittest

    class BrokenTest(unittest.TestCase):
        def test_it_fails(self):
            self.fail("the reason it failed")
"""


def run(files: dict[str, str]) -> tuple[int, str]:
    with tempfile.TemporaryDirectory() as directory:
        for name, source in files.items():
            Path(directory, name).write_text(textwrap.dedent(source), encoding="utf-8")
        printed = io.StringIO()
        with contextlib.redirect_stdout(printed), contextlib.redirect_stderr(printed):
            code = run_tests.main(["--directory", directory, "--jobs", "2"])
        # Finding the tests imported them: the next directory has modules of the same names.
        for name in [name for name in sys.modules if name.startswith("test_sample_")]:
            del sys.modules[name]
        return code, printed.getvalue()


class RunTestsTest(unittest.TestCase):
    def test_every_class_runs_in_a_process_of_its_own_and_the_counts_add_up(self):
        code, printed = run({"test_sample_passing.py": PASSING})
        self.assertEqual(code, 0, printed)
        self.assertIn("ok      test_sample_passing.FirstTest  2 tests", printed)
        self.assertIn("ok      test_sample_passing.SecondTest  1 tests", printed)
        self.assertIn("Ran 3 of 3 tests", printed)

    def test_a_failing_class_fails_the_run_and_shows_its_output(self):
        code, printed = run({"test_sample_passing.py": PASSING, "test_sample_failing.py": FAILING})
        self.assertEqual(code, 1, printed)
        self.assertIn("FAILED  test_sample_failing.BrokenTest", printed)
        self.assertIn("the reason it failed", printed)
        self.assertIn("ok      test_sample_passing.FirstTest", printed)

    def test_a_file_that_cannot_be_loaded_fails_the_run(self):
        code, printed = run({"test_sample_unloadable.py": "import a_module_that_does_not_exist\n"})
        self.assertEqual(code, 1, printed)
        self.assertIn("could not be loaded", printed)

    def test_no_tests_at_all_fails_the_run(self):
        code, printed = run({})
        self.assertEqual(code, 1, printed)

    def test_a_module_of_long_tests_gets_a_process_for_each_test(self):
        with tempfile.TemporaryDirectory() as directory:
            Path(directory, "test_sample_long.py").write_text(textwrap.dedent(PASSING), encoding="utf-8")
            suite = unittest.TestLoader().discover(directory, pattern="test_*.py")
            del sys.modules["test_sample_long"]
        self.assertEqual(run_tests.units(suite, ("test_sample_long",)), {
            "test_sample_long.FirstTest.test_one": 1,
            "test_sample_long.FirstTest.test_two": 1,
            "test_sample_long.SecondTest.test_three": 1,
        })
        self.assertEqual(run_tests.units(suite, ()), {"test_sample_long.FirstTest": 2, "test_sample_long.SecondTest": 1})

    def test_the_slow_modules_start_first(self):
        names = ["test_gps_route.A", "test_bms_server.B", "test_bms_physics.C", "test_alpha.D"]
        self.assertEqual(run_tests.ordered(names), ["test_bms_physics.C", "test_bms_server.B", "test_alpha.D", "test_gps_route.A"])

    def test_the_count_of_tests_run_is_read_from_the_output(self):
        self.assertEqual(run_tests.ran("...\n-----\nRan 3 tests in 0.001s\n\nOK\n"), 3)
        self.assertEqual(run_tests.ran("Ran 1 test in 0.001s\n"), 1)
        self.assertEqual(run_tests.ran("Traceback (most recent call last):\n"), 0)


if __name__ == "__main__":
    unittest.main()
