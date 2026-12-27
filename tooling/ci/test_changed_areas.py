import unittest

from changed_areas import AREAS, decide


def running(paths, event="pull_request", ref="refs/pull/1/merge"):
    return {area for area, run in decide(paths, event, ref).items() if run}


class ChangedAreasTest(unittest.TestCase):
    def test_anything_but_a_pull_request_runs_everything(self):
        for event in ("push", "workflow_dispatch", "schedule"):
            self.assertEqual(running(["docs/README.md"], event, "refs/heads/release"), set(AREAS))
        self.assertEqual(running(["docs/README.md"], "push", "refs/heads/main"), set(AREAS))

    def test_main_skips_the_simulator_tests_when_nothing_they_check_changed_since_they_passed(self):
        for since in ([], ["apps/api-go/routes/api.go", "docs/a.md", "tooling/release/ship.py"]):
            run = decide(["docs/a.md"], "push", "refs/heads/main", since)
            self.assertEqual({area for area, runs in run.items() if runs}, set(AREAS) - {"simulators"}, since)

    def test_main_runs_the_simulator_tests_for_what_they_check_or_an_unknown_last_pass(self):
        for since in (["tooling/simulators/bms/physics.py"], ["contracts/sparkplug/sparkplug_b.proto"], [".github/workflows/ci.yml"], ["something-new/file.txt"], None):
            self.assertTrue(decide(["docs/a.md"], "push", "refs/heads/main", since)["simulators"], since)

    def test_only_main_reads_the_paths_since_the_tests_passed(self):
        self.assertEqual({area for area, run in decide(["docs/a.md"], "push", "refs/heads/release", []).items() if run}, set(AREAS))
        self.assertEqual({area for area, run in decide(["apps/portal/src/a.tsx"], "pull_request", "refs/pull/1/merge", ["tooling/simulators/x.py"]).items() if run}, {"web"})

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

    def test_portal_change(self):
        self.assertEqual(running(["apps/portal/src/automation/Automation.tsx"]), {"web"})

    def test_package_change_reaches_the_docs(self):
        self.assertEqual(running(["packages/ui/src/button.tsx"]), {"web", "docs"})

    def test_api_change(self):
        for path in ("apps/api-go/domain/devices/read.go", "tooling/api-go/prepare-test-db", "tooling/contracts/check-openapi.mjs", "deploy/docker/api/Dockerfile", ".github/workflows/api-go.yml"):
            self.assertEqual(running([path]), {"api"}, path)

    def test_the_starters_generator_reaches_the_starters(self):
        self.assertEqual(running(["apps/api-go/domain/firmware/starter.go"]), {"api", "starters"})

    def test_help_articles_reach_the_docs_and_the_portal(self):
        # The portal's guide check, unit tests and end-to-end specs read them.
        self.assertEqual(running(["apps/api-go/resources/help/devices.md"]), {"api", "web", "docs"})

    def test_files_the_api_tests_read_elsewhere_reach_the_api(self):
        # release_role_test.go runs the script; kept_branding_test.go compares the manifests.
        self.assertEqual(running(["deploy/release/api-go-role.sql"]), {"api"})
        self.assertEqual(running(["apps/portal/vite.config.ts"]), {"web", "api"})

    def test_runtime_change(self):
        self.assertEqual(running(["services/runtime/internal/rules/eval.go"]), {"runtime"})

    def test_the_brokers_files_run_its_acceptance_test_in_the_runtime_job(self):
        for path in ("deploy/release/mosquitto.conf", "deploy/docker/runtime/Dockerfile", "tooling/release/verify_mosquitto.py"):
            self.assertEqual(running([path]), {"runtime"}, path)

    def test_the_component_gallery_is_checked_with_the_web(self):
        self.assertEqual(running(["apps/storybook/src/button.stories.tsx"]), {"web"})

    def test_runtime_schema_reaches_the_api(self):
        self.assertEqual(running(["services/runtime/internal/storage/schema.sql"]), {"runtime", "api"})

    def test_sdk_change(self):
        self.assertEqual(running(["firmware/sdk/src/session.c"]), {"sdk", "api", "starters"})

    def test_the_starters_firmware_runs_the_starters(self):
        self.assertEqual(running(["firmware/starters/targets.json"]), {"api", "starters"})

    def test_the_boards_firmware_has_a_workflow_of_its_own(self):
        # firmware-waveshare.yml builds it; the Tooling job tests its wire codec anyway.
        self.assertEqual(running(["firmware/waveshare-audio/main/network.c"]), set())

    def test_simulators(self):
        self.assertEqual(running(["tooling/simulators/bms.py"]), {"simulators", "adapters", "docs"})

    def test_areas_combine(self):
        self.assertEqual(running(["apps/portal/src/a.tsx", "services/adapters/src/b.ts", "docs/c.md"]), {"web", "adapters"})


if __name__ == "__main__":
    unittest.main()
