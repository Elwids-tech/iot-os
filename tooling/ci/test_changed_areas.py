import unittest

from changed_areas import AREAS, decide


def running(paths, event="pull_request", ref="refs/pull/1/merge"):
    return {area for area, run in decide(paths, event, ref).items() if run}


def on_main(paths, since_api_passed):
    return {area for area, run in decide(paths, "push", "refs/heads/main", since_api_passed).items() if run}


class ChangedAreasTest(unittest.TestCase):
    def test_anything_but_a_pull_request_runs_everything(self):
        for event in ("push", "workflow_dispatch", "schedule"):
            self.assertEqual(running(["docs/README.md"], event, "refs/heads/release"), set(AREAS))
        self.assertEqual(running(["docs/README.md"], "push", "refs/heads/main"), set(AREAS))

    def test_main_skips_the_php_suite_when_nothing_it_checks_changed_since_it_passed(self):
        for since in ([], ["apps/api-go/x.go", "docs/a.md"], ["apps/portal/src/a.tsx", "services/runtime/internal/rules/eval.go"]):
            self.assertEqual(on_main(["docs/a.md"], since), set(AREAS) - {"api"}, since)

    def test_main_runs_the_php_suite_for_what_it_checks(self):
        for path in ("apps/api/app/Domain/Devices/Device.php", "contracts/openapi/openapi.json", "firmware/sdk/src/session.c", "services/runtime/internal/storage/schema.sql"):
            self.assertEqual(on_main(["docs/a.md"], ["docs/a.md", path]), set(AREAS), path)

    def test_main_runs_the_php_suite_for_a_change_in_an_earlier_push(self):
        # The push changes only the portal, but the suite has not passed since a PHP change.
        self.assertEqual(on_main(["apps/portal/src/a.tsx"], ["apps/api/routes/api.php", "apps/portal/src/a.tsx"]), set(AREAS))

    def test_main_runs_the_php_suite_for_shared_or_unknown_paths(self):
        for path in (".github/workflows/ci.yml", "tooling/ci/changed_areas.py", "pnpm-lock.yaml", "something-new/file.txt"):
            self.assertEqual(on_main([path], [path]), set(AREAS), path)

    def test_main_runs_the_php_suite_when_its_last_pass_is_not_known(self):
        self.assertEqual(on_main(["apps/api-go/x.go"], None), set(AREAS))

    def test_main_skips_the_simulator_tests_when_nothing_they_check_changed_since_they_passed(self):
        for since in ([], ["apps/api/routes/api.php", "docs/a.md", "tooling/release/ship.py"]):
            run = decide(["docs/a.md"], "push", "refs/heads/main", None, since)
            self.assertEqual({area for area, runs in run.items() if runs}, set(AREAS) - {"simulators"}, since)

    def test_main_runs_the_simulator_tests_for_what_they_check_or_an_unknown_last_pass(self):
        for since in (["tooling/simulators/bms/physics.py"], ["contracts/sparkplug/sparkplug_b.proto"], [".github/workflows/ci.yml"], ["something-new/file.txt"], None):
            self.assertTrue(decide(["docs/a.md"], "push", "refs/heads/main", [], since)["simulators"], since)

    def test_main_decides_the_php_suite_and_the_simulator_tests_apart(self):
        run = decide(["docs/a.md"], "push", "refs/heads/main", ["apps/api/routes/api.php"], ["docs/a.md"])
        self.assertEqual((run["api"], run["simulators"]), (True, False))
        run = decide(["docs/a.md"], "push", "refs/heads/main", ["docs/a.md"], ["tooling/simulators/gps_route.py"])
        self.assertEqual((run["api"], run["simulators"]), (False, True))

    def test_only_main_reads_the_paths_since_the_suite_passed(self):
        self.assertEqual({area for area, run in decide(["docs/a.md"], "push", "refs/heads/release", []).items() if run}, set(AREAS))
        self.assertEqual({area for area, run in decide(["apps/portal/src/a.tsx"], "pull_request", "refs/pull/1/merge", ["apps/api/x.php"]).items() if run}, {"web"})

    def test_an_empty_diff_runs_everything(self):
        self.assertEqual(running([]), set(AREAS))
        self.assertEqual(running(["", "  "]), set(AREAS))

    def test_shared_files_run_everything(self):
        for path in ("contracts/devices/v1/device.schema.json", ".github/workflows/ci.yml", "pnpm-lock.yaml", ".nvmrc", "go.work", "tooling/ci/changed_areas.py"):
            self.assertEqual(running([path]), set(AREAS), path)

    def test_the_public_api_contract_skips_the_device_side(self):
        self.assertEqual(running(["contracts/openapi/openapi.json", "contracts/agents/tools.json"]), {"api", "web", "docs"})

    def test_an_unknown_path_runs_everything(self):
        self.assertEqual(running(["apps/portal/src/x.tsx", "something-new/file.txt"]), set(AREAS))

    def test_documentation_runs_nothing(self):
        self.assertEqual(running(["docs/dev/gotchas.md", "specs/041-laravel-go-api/tasks.md", "README.md", "AGENTS.md"]), set())

    def test_go_build_of_the_api_runs_nothing_here(self):
        self.assertEqual(running(["apps/api-go/internal/x.go", "tooling/api-go/prepare-test-db"]), set())

    def test_portal_change(self):
        self.assertEqual(running(["apps/portal/src/automation/Automation.tsx"]), {"web"})

    def test_package_change_reaches_the_docs(self):
        self.assertEqual(running(["packages/ui/src/button.tsx"]), {"web", "docs"})

    def test_api_change(self):
        self.assertEqual(running(["apps/api/app/Domain/Devices/Device.php"]), {"api", "starters"})

    def test_help_articles_reach_the_docs(self):
        self.assertEqual(running(["apps/api/resources/help/devices.md"]), {"api", "starters", "docs"})

    def test_runtime_change(self):
        self.assertEqual(running(["services/runtime/internal/rules/eval.go"]), {"runtime"})

    def test_runtime_schema_reaches_the_api(self):
        self.assertEqual(running(["services/runtime/internal/storage/schema.sql"]), {"runtime", "api"})

    def test_sdk_change(self):
        self.assertEqual(running(["firmware/sdk/src/session.c"]), {"sdk", "api", "starters"})

    def test_other_firmware_runs_the_starters_only(self):
        self.assertEqual(running(["firmware/waveshare-audio/main/network.c"]), {"starters"})

    def test_simulators(self):
        self.assertEqual(running(["tooling/simulators/bms.py"]), {"simulators", "adapters", "docs"})

    def test_areas_combine(self):
        self.assertEqual(running(["apps/portal/src/a.tsx", "services/adapters/src/b.ts", "docs/c.md"]), {"web", "adapters"})


if __name__ == "__main__":
    unittest.main()
