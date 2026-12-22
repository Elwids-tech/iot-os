import pathlib
import re
import unittest

from last_pass import last_pass

JOB = "API (PostgreSQL)"
PASSED = {"name": JOB, "conclusion": "success"}
FAILED = {"name": JOB, "conclusion": "failure"}
SKIPPED = {"name": JOB, "conclusion": "skipped"}
OTHER = {"name": "Web (TypeScript)", "conclusion": "success"}


def push(run, commit, **changes):
    return {"id": run, "head_sha": commit, "event": "push", "head_branch": "main", "status": "completed", **changes}


class LastPassTest(unittest.TestCase):
    def find(self, runs, jobs):
        return last_pass(runs, lambda run: jobs.get(run, []), JOB)

    def test_the_newest_run_whose_job_passed(self):
        runs = [push(1, "aaa"), push(3, "ccc"), push(2, "bbb")]
        self.assertEqual(self.find(runs, {1: [PASSED], 2: [PASSED, OTHER], 3: [OTHER, SKIPPED]}), "bbb")

    def test_a_failed_or_skipped_job_is_passed_over(self):
        runs = [push(3, "ccc"), push(2, "bbb"), push(1, "aaa")]
        self.assertEqual(self.find(runs, {3: [SKIPPED], 2: [FAILED], 1: [PASSED]}), "aaa")

    def test_a_cancelled_run_counts_only_if_the_job_had_passed(self):
        runs = [push(2, "bbb", conclusion="cancelled"), push(1, "aaa")]
        self.assertEqual(self.find(runs, {2: [OTHER], 1: [PASSED]}), "aaa")
        self.assertEqual(self.find(runs, {2: [PASSED], 1: [PASSED]}), "bbb")

    def test_only_finished_pushes_to_main_count(self):
        runs = [
            push(4, "ddd", status="in_progress"),
            push(3, "ccc", event="pull_request"),
            push(2, "bbb", head_branch="release"),
        ]
        self.assertIsNone(self.find(runs, {4: [PASSED], 3: [PASSED], 2: [PASSED]}))

    def test_no_run_gives_nothing(self):
        self.assertIsNone(self.find([], {}))
        self.assertIsNone(self.find([push(1, "aaa")], {1: [SKIPPED]}))

    def test_ci_asks_for_the_php_suite_by_the_name_its_job_has(self):
        workflow = (pathlib.Path(__file__).resolve().parents[2] / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        name = re.search(r"^  api:\n    name: (.+)$", workflow, re.MULTILINE).group(1)
        self.assertIn(f"--job '{name}'", workflow)


if __name__ == "__main__":
    unittest.main()
