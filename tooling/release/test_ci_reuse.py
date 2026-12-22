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


class Waiting(unittest.TestCase):
    """A release dispatched while main's CI runs on the commit waits for that run."""

    RUNNING = {"id": 7, "status": "in_progress", "conclusion": None}
    FAILED = {"id": 7, "status": "completed", "conclusion": "failure"}

    def settle(self, answers, wait=2400):
        clock = {"now": 0.0}
        reads = iter(answers)
        said = []

        def sleep(seconds):
            clock["now"] += seconds

        gathered = ci_reuse.settle(lambda: next(reads), wait, sleep=sleep, clock=lambda: clock["now"], say=said.append)
        return ci_reuse.decide(*gathered)[0], clock["now"], said

    def test_it_waits_for_main_s_run_and_reuses_it(self):
        answers = [([self.RUNNING], {}, []), ([self.RUNNING], {}, []), ([GREEN], {7: [GO_PASSED]}, [])]
        check, waited, said = self.settle(answers)
        self.assertEqual(check, "none")
        self.assertEqual(waited, 2 * ci_reuse.POLL)
        self.assertIn("waiting for it", said[0])

    def test_a_run_that_fails_while_waited_for_checks_everything(self):
        check, _, _ = self.settle([([self.RUNNING], {}, []), ([self.FAILED], {}, [])])
        self.assertEqual(check, "full")

    def test_it_gives_up_after_the_wait_and_checks_everything(self):
        check, waited, _ = self.settle([([self.RUNNING], {}, [])] * 100, wait=90)
        self.assertEqual(check, "full")
        self.assertEqual(waited, 90)

    def test_nothing_running_or_already_green_does_not_wait(self):
        self.assertEqual(self.settle([([], {}, [])])[:2], ("full", 0))
        self.assertEqual(self.settle([([GREEN, self.RUNNING | {"id": 8}], {7: [GO_PASSED]}, [])])[:2], ("none", 0))

    def test_a_rerun_in_progress_after_a_failure_is_waited_for(self):
        rerun = {"id": 7, "status": "in_progress", "conclusion": None, "run_attempt": 2}
        check, waited, _ = self.settle([([rerun], {}, []), ([GREEN], {7: [GO_PASSED]}, [])])
        self.assertEqual((check, waited), ("none", ci_reuse.POLL))


class Workflow(unittest.TestCase):
    """The release builds only on a verified commit, whichever check verified it."""

    def setUp(self):
        self.jobs = yaml.safe_load((HERE.parents[1] / ".github/workflows/release.yml").read_text())["jobs"]

    def test_the_go_job_name_is_the_one_ci_gives_it(self):
        ci = yaml.safe_load((HERE.parents[1] / ".github/workflows/ci.yml").read_text())["jobs"]
        go = yaml.safe_load((HERE.parents[1] / ".github/workflows/api-go.yml").read_text())["jobs"]
        self.assertEqual(ci["api-go"]["uses"], "./.github/workflows/api-go.yml")
        self.assertEqual(ci_reuse.GO_JOB, "api-go / " + go["api-go"]["name"])

    def test_the_reuse_check_outlasts_its_longest_wait(self):
        self.assertGreater(self.jobs["ci-reuse"]["timeout-minutes"], ci_reuse.WAIT_MINUTES)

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
