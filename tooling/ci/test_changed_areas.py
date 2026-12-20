import unittest

from changed_areas import AREAS, decide


def running(paths, event="pull_request", ref="refs/pull/1/merge"):
    return {area for area, run in decide(paths, event, ref).items() if run}


class ChangedAreasTest(unittest.TestCase):
    def test_anything_but_a_pull_request_runs_everything(self):
        for event in ("push", "workflow_dispatch", "schedule"):
            self.assertEqual(running(["docs/README.md"], event, "refs/heads/release"), set(AREAS))
        self.assertEqual(running(["docs/README.md"], "push", "refs/heads/main"), set(AREAS))

    def test_main_skips_the_php_suite_for_the_go_build_alone(self):
        self.assertEqual(running(["apps/api-go/x.go", "specs/041-laravel-go-api/tasks.md"], "push", "refs/heads/main"), set(AREAS) - {"api"})
        self.assertEqual(running(["apps/api-go/x.go", "docs/a.md"], "push", "refs/heads/main"), set(AREAS))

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
