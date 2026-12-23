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

    def test_a_step_must_have_run_and_passed_when_one_is_named(self):
        def tooling(step):
            return {"name": "Tooling (Python)", "conclusion": "success", "steps": [{"name": "Set up job", "conclusion": "success"}, {"name": "Simulator tests", "conclusion": step}]}
        runs = [push(3, "ccc"), push(2, "bbb"), push(1, "aaa")]
        jobs = {3: [tooling("skipped")], 2: [{"name": "Tooling (Python)", "conclusion": "success"}], 1: [tooling("success")]}
        find = lambda step: last_pass(runs, lambda run: jobs.get(run, []), "Tooling (Python)", step)
        self.assertEqual(find("Simulator tests"), "aaa")
        self.assertEqual(find(None), "ccc")
        self.assertIsNone(find("Another step"))

    def test_ci_asks_for_the_simulator_tests_by_the_names_their_job_and_step_have(self):
        workflow = (pathlib.Path(__file__).resolve().parents[2] / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        name = re.search(r"^  tooling:\n    name: (.+)$", workflow, re.MULTILINE).group(1)
        self.assertIn(f"since simulators '{name}' 'Simulator tests'", workflow)
        self.assertIn("      - name: Simulator tests\n", workflow)

    def test_ci_asks_for_the_php_suite_by_the_name_its_job_has(self):
        workflow = (pathlib.Path(__file__).resolve().parents[2] / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        name = re.search(r"^  api:\n    name: (.+)$", workflow, re.MULTILINE).group(1)
        self.assertIn(f"since api '{name}'", workflow)


if __name__ == "__main__":
    unittest.main()
