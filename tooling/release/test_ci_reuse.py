"""A release reuses the CI main already ran on its commit, and runs what it lacks."""
from pathlib import Path
import sys
import unittest
import unittest.mock

import yaml

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import ci_reuse  # noqa: E402

GREEN = {"id": 7, "status": "completed", "conclusion": "success"}
GO_PASSED = {"name": ci_reuse.GO_JOB, "conclusion": "success"}
PHP_SKIPPED = {"name": "API (PostgreSQL)", "conclusion": "skipped"}


class Decide(unittest.TestCase):
    def test_no_run_on_main_checks_everything(self):
        self.assertEqual(ci_reuse.decide([], {}, [])[0], "full")

    def test_a_red_or_unfinished_run_checks_everything(self):
        red = {"id": 7, "status": "completed", "conclusion": "failure"}
        running = {"id": 8, "status": "in_progress", "conclusion": None}
        self.assertEqual(ci_reuse.decide([red, running], {}, [])[0], "full")

    def test_a_green_run_with_the_go_suite_needs_nothing(self):
        self.assertEqual(ci_reuse.decide([GREEN], {7: [GO_PASSED, PHP_SKIPPED]}, [])[0], "none")

    def test_a_rerun_that_passed_counts(self):
        failed = {"id": 6, "status": "completed", "conclusion": "failure"}
        self.assertEqual(ci_reuse.decide([failed, GREEN], {7: [GO_PASSED]}, [])[0], "none")

    def test_a_skipped_go_suite_runs_it(self):
        self.assertEqual(ci_reuse.decide([GREEN], {7: [PHP_SKIPPED]}, [])[0], "go")

    def test_a_nightly_go_run_on_the_commit_covers_it(self):
        nightly = {"id": 9, "status": "completed", "conclusion": "success"}
        self.assertEqual(ci_reuse.decide([GREEN], {7: []}, [nightly])[0], "none")
        failed = {"id": 9, "status": "completed", "conclusion": "failure"}
        self.assertEqual(ci_reuse.decide([GREEN], {7: []}, [failed])[0], "go")

    def test_unreadable_runs_check_everything(self):
        output = HERE / ".ci-reuse-output.test"
        try:
            with unittest.mock.patch.object(ci_reuse, "gather", side_effect=OSError("offline")), unittest.mock.patch.dict("os.environ", {"GH_TOKEN": "x"}):
                ci_reuse.main(["--repository", "o/r", "--commit", "c", "--output", str(output)])
            self.assertEqual(output.read_text(), "run=full\n")
        finally:
            output.unlink(missing_ok=True)


class Workflow(unittest.TestCase):
    """The release builds only on a verified commit, whichever check verified it."""

    def setUp(self):
        self.jobs = yaml.safe_load((HERE.parents[1] / ".github/workflows/release.yml").read_text())["jobs"]

    def test_the_go_job_name_is_the_one_ci_gives_it(self):
        ci = yaml.safe_load((HERE.parents[1] / ".github/workflows/ci.yml").read_text())["jobs"]
        go = yaml.safe_load((HERE.parents[1] / ".github/workflows/api-go.yml").read_text())["jobs"]
        self.assertEqual(ci["api-go"]["uses"], "./.github/workflows/api-go.yml")
        self.assertEqual(ci_reuse.GO_JOB, "api-go / " + go["api-go"]["name"])

    def test_verification_follows_the_reuse_check(self):
        self.assertIn("needs.ci-reuse.outputs.run == 'full'", self.jobs["verify"]["if"])
        self.assertIn("needs.ci-reuse.outputs.run == 'go'", self.jobs["verify-go"]["if"])
        self.assertEqual(self.jobs["verify-go"]["uses"], "./.github/workflows/api-go.yml")

    def test_images_wait_for_whichever_check_ran(self):
        for name in ("images", "api-go-image"):
            job = self.jobs[name]
            self.assertTrue({"ci-reuse", "verify", "verify-go", "release-checks", "api-build"} <= set(job["needs"]), name)
            condition = job["if"]
            self.assertIn("!cancelled()", condition, name)
            self.assertIn("needs.ci-reuse.result == 'success'", condition, name)
            self.assertIn("needs.verify.result == 'success' || needs.verify.result == 'skipped' && needs.ci-reuse.outputs.run != 'full'", condition, name)
            self.assertIn("needs.verify-go.result == 'success' || needs.verify-go.result == 'skipped' && needs.ci-reuse.outputs.run != 'go'", condition, name)
            self.assertIn("needs.release-checks.result == 'success'", condition, name)


if __name__ == "__main__":
    unittest.main()
