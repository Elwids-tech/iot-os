"""Shipping to the pilot in one command: the order of its steps, what it resumes and the host helpers."""
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time
import unittest
import unittest.mock

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
sys.path.insert(0, str(HERE / "pilot"))
import keep_route  # noqa: E402
import pilot_ship  # noqa: E402
import stage_release  # noqa: E402

COMMIT = "718d839c54ee1dc3a10ce298db1589bbea30de7d"
RUNNING = "fd9259742b9e9c76ea4cc65856b17df426663a1b"
CONFIG = {"PILOT_APP_HOST": "operator@host.example.test", "PILOT_REPO": "owner/name"}


class FakeShell:
    """Records what would leave this process and answers from a table."""

    def __init__(self, runs=None):
        self.calls: list[str] = []
        self.runs = runs or {}  # run id -> list of statuses it reports in turn
        self.exits: dict[str, str | list[str]] = {}  # log -> its EXIT= line, or the lines it shows in turn
        self.current = RUNNING
        self.route_count = "0"

    def local(self, argv, check=True, cwd=None):
        self.calls.append("local " + " ".join(argv))
        if argv[:2] == ["git", "ls-remote"]:
            return f"{COMMIT}\trefs/heads/main\n"
        if argv[:3] == ["gh", "workflow", "run"]:
            return "https://github.com/owner/name/actions/runs/%d\n" % (len([c for c in self.calls if c.startswith("local gh workflow run")]) + 100)
        if argv[:3] == ["gh", "run", "view"]:
            run = int(argv[3])
            statuses = self.runs.setdefault(run, [("completed", "success")])
            status, conclusion = statuses.pop(0) if len(statuses) > 1 else statuses[0]
            return json.dumps({"status": status, "conclusion": conclusion, "headSha": COMMIT})
        return ""

    def ssh(self, command, check=True, stdin=None):
        self.calls.append("ssh " + command)
        if "current-release.json" in command and command.startswith("cat"):
            return json.dumps({"commit": self.current})
        if "grep '^EXIT=' " in command:
            answer = self.exits.get(command.split("grep '^EXIT=' ")[1].split()[0].rsplit("/", 1)[1], "EXIT=0")
            if isinstance(answer, list):
                answer = answer.pop(0) if len(answer) > 1 else answer[0]
            return answer + "\n"
        if command.startswith("grep -c "):
            return self.route_count + "\n"
        if "Preflight" in command or "--preflight" in command:
            return "Running release.\nPreflight passed for 718d839c54ee. Nothing was changed.\n"
        return ""

    def scp(self, files, directory):
        self.calls.append(f"scp {len(files)} files to {directory}")


class Clock:
    def __init__(self):
        self.now = 0.0

    def __call__(self):
        return self.now

    def sleep(self, seconds):
        self.now += seconds


def ship(shell, build="go", state=None):
    clock = Clock()
    said: list[str] = []
    instance = pilot_ship.Ship(shell, CONFIG, "main", build, Path(state or tempfile.mkdtemp()), say=said.append, sleep=clock.sleep, clock=clock)
    instance.said = said
    return instance


class Config(unittest.TestCase):
    def test_the_environment_wins_over_the_file(self):
        with tempfile.TemporaryDirectory() as folder:
            file = Path(folder) / "pilot-ship.env"
            file.write_text("# where\nPILOT_APP_HOST=file@example.test\nPILOT_API_BUILD='go'\n")
            config = pilot_ship.read_config(file, {"PILOT_APP_HOST": "env@example.test", "HOME": "/x"})
        self.assertEqual(config, {"PILOT_APP_HOST": "env@example.test", "PILOT_API_BUILD": "go"})

    def test_a_missing_file_is_fine(self):
        self.assertEqual(pilot_ship.read_config(Path("/nonexistent/pilot-ship.env"), {}), {})

    def test_a_run_id_is_read_from_gh_output(self):
        self.assertEqual(pilot_ship.run_id_of("https://github.com/o/r/actions/runs/50700672982\n"), 50700672982)
        self.assertIsNone(pilot_ship.run_id_of("nothing here"))


class Plan(unittest.TestCase):
    def test_a_go_release_stages_a_php_twin(self):
        s = ship(FakeShell(), "go")
        s.commit = COMMIT
        self.assertEqual(s.directory, "/srv/elwids/private/releases/718d839-go")
        self.assertEqual(s.twin, "/srv/elwids/private/releases/718d839")

    def test_a_php_release_has_no_twin(self):
        s = ship(FakeShell(), "php")
        s.commit = COMMIT
        self.assertEqual(s.directory, "/srv/elwids/private/releases/718d839")
        self.assertIsNone(s.twin)

    def test_shipping_what_already_runs_is_refused(self):
        shell = FakeShell()
        shell.current = COMMIT
        shell.exits["ship.log"] = ""  # not shipped from this release's folder
        with self.assertRaisesRegex(pilot_ship.Failure, "already runs 718d839"):
            ship(shell).plan(True, False)

    def test_shipping_what_already_runs_is_refused_when_its_ship_failed(self):
        shell = FakeShell()
        shell.current = COMMIT
        shell.exits["ship.log"] = "EXIT=1"
        with self.assertRaisesRegex(pilot_ship.Failure, "already runs 718d839"):
            ship(shell).plan(True, False)

    def test_a_release_shipped_by_hand_carries_on_after_the_ship(self):
        shell = FakeShell()
        shell.current = COMMIT  # ship.log in 718d839-go ends EXIT=0
        s = ship(shell, "go")
        s.plan(False, False)  # nothing left to ship, so no --yes is needed
        self.assertTrue(s.shipped)
        self.assertTrue(any("carrying on after the ship" in line for line in s.said))
        self.assertTrue(any("grep '^EXIT=' /srv/elwids/private/releases/718d839-go/ship.log" in c for c in shell.calls))

    def test_it_will_not_ship_without_a_yes_when_nobody_can_answer(self):
        with self.assertRaisesRegex(pilot_ship.Failure, "pass --yes"):
            ship(FakeShell()).plan(False, False)

    def test_it_lists_migrations_so_checks_json_is_looked_at(self):
        shell = FakeShell()
        original = shell.local
        shell.local = lambda argv, check=True, cwd=None: "apps/api/database/migrations/2026_12_21_000100_create_things.php\n" if argv[:2] == ["git", "diff"] else original(argv, check, cwd)
        s = ship(shell)
        s.plan(True, False)
        self.assertTrue(any("create_things" in line for line in s.said))
        self.assertEqual(s.running, RUNNING)


class Waiting(unittest.TestCase):
    def test_a_run_that_finishes_is_not_dispatched_again(self):
        shell = FakeShell({7: [("in_progress", None), ("completed", "success")]})
        s = ship(shell)
        again = unittest.mock.Mock()
        self.assertEqual(s.wait(7, again), (7, "success"))
        again.assert_not_called()

    def test_a_run_stuck_in_the_queue_is_cancelled_and_dispatched_again(self):
        shell = FakeShell({7: [("queued", None)], 8: [("in_progress", None), ("completed", "success")]})
        s = ship(shell)
        run, conclusion = s.wait(7, lambda: 8)
        self.assertEqual((run, conclusion), (8, "success"))
        self.assertTrue(any(c.startswith("local gh run cancel 7") for c in shell.calls))
        self.assertGreaterEqual(s.clock(), pilot_ship.QUEUED_LIMIT)

    def test_a_run_that_starts_in_time_keeps_its_place(self):
        shell = FakeShell({7: [("queued", None), ("queued", None), ("in_progress", None), ("completed", "success")]})
        s = ship(shell)
        self.assertEqual(s.wait(7, lambda: 99), (7, "success"))

    def test_a_run_that_never_finishes_is_given_up_on(self):
        s = ship(FakeShell({7: [("in_progress", None)]}))
        with self.assertRaisesRegex(pilot_ship.Failure, "did not finish"):
            s.wait(7)


class Resume(unittest.TestCase):
    def args(self, **given):
        base = dict(ref="main", release_run=None, preflight_only=False, skip_drill=False, no_docs_ref=True, restart=False, yes=True)
        return unittest.mock.Mock(**{**base, **given})

    def stubbed(self, state, **given):
        s = ship(FakeShell(), "go", state)
        ran: list[str] = []
        for name in pilot_ship.STEPS:
            setattr(s, f"step_{name}", lambda *a, _name=name: ran.append(_name))
        s.ran = ran
        return s, self.args(**given)

    def test_every_step_runs_in_order(self):
        with tempfile.TemporaryDirectory() as state:
            s, args = self.stubbed(state)
            s.run(args)
            self.assertEqual(s.ran, list(pilot_ship.STEPS))

    def test_a_step_that_fails_is_run_again_and_the_ones_before_it_are_not(self):
        with tempfile.TemporaryDirectory() as state:
            s, args = self.stubbed(state)
            s.step_stage = unittest.mock.Mock(side_effect=pilot_ship.Failure("sha mismatch"))
            with self.assertRaises(pilot_ship.Failure):
                s.run(args)
            self.assertEqual(s.ran, ["release", "export", "download", "upload"])
            again, args = self.stubbed(state)
            again.run(args)
            self.assertEqual(again.ran, ["stage", "drill", "preflight", "ship", "after"])

    def test_restart_forgets_what_was_done(self):
        with tempfile.TemporaryDirectory() as state:
            first, args = self.stubbed(state)
            first.run(args)
            again, args = self.stubbed(state, restart=True)
            again.run(args)
            self.assertEqual(again.ran, list(pilot_ship.STEPS))

    def test_preflight_only_stops_before_the_ship(self):
        with tempfile.TemporaryDirectory() as state:
            s, args = self.stubbed(state, preflight_only=True)
            s.run(args)
            self.assertEqual(s.ran, ["release", "export", "download", "upload", "stage", "drill", "preflight"])
            later, args = self.stubbed(state)
            later.run(args)
            self.assertEqual(later.ran, ["ship", "after"])

    def test_a_rerun_after_a_ship_by_hand_runs_only_the_after_step(self):
        with tempfile.TemporaryDirectory() as state:
            first, args = self.stubbed(state)
            first.step_ship = unittest.mock.Mock(side_effect=pilot_ship.Failure("the ship hung; finished by hand"))
            with self.assertRaises(pilot_ship.Failure):
                first.run(args)
            again, args = self.stubbed(state)
            again.sh.current = COMMIT
            again.run(args)
            self.assertEqual(again.ran, ["after"])

    def test_a_rerun_with_no_state_after_a_ship_by_hand_runs_only_the_after_step(self):
        with tempfile.TemporaryDirectory() as state:
            s, args = self.stubbed(state, restart=True)
            s.sh.current = COMMIT
            s.run(args)
            self.assertEqual(s.ran, ["after"])

    def test_skipping_the_drill_is_said_and_not_run(self):
        with tempfile.TemporaryDirectory() as state:
            s, args = self.stubbed(state, skip_drill=True)
            s.run(args)
            self.assertNotIn("drill", s.ran)
            self.assertTrue(any("skipped" in line for line in s.said))


class OnTheHost(unittest.TestCase):
    def test_both_manifests_are_preflighted_and_the_twin_uses_the_go_tooling(self):
        shell = FakeShell()
        s = ship(shell, "go")
        s.commit, s.running = COMMIT, RUNNING
        s.step_preflight()
        commands = [c for c in shell.calls if "--preflight" in c]
        self.assertEqual(len(commands), 2)
        self.assertIn("cd /srv/elwids/private/releases/718d839 ", commands[1])
        self.assertIn("releases/718d839-go/staged/tooling/release/ship.py", commands[1])
        self.assertIn("--expect-current fd9259742b9e", commands[1])

    def test_a_preflight_that_does_not_pass_stops_the_ship(self):
        shell = FakeShell()
        shell.ssh = lambda command, check=True, stdin=None: "Refusing: the running release is not fd9259742b9e\n"
        s = ship(shell)
        s.commit, s.running = COMMIT, RUNNING
        with self.assertRaisesRegex(pilot_ship.Failure, "did not pass"):
            s.step_preflight()

    def test_a_ship_that_failed_earlier_is_not_started_again(self):
        shell = FakeShell()
        shell.exits["ship.log"] = "EXIT=1"
        s = ship(shell)
        s.commit, s.running = COMMIT, RUNNING
        with self.assertRaisesRegex(pilot_ship.Failure, "earlier ship ended EXIT=1"):
            s.step_ship()
        self.assertFalse(any("setsid" in c for c in shell.calls))

    def test_a_ship_that_already_passed_is_left_alone(self):
        shell = FakeShell()
        s = ship(shell)
        s.commit, s.running = COMMIT, RUNNING
        s.step_ship()
        self.assertFalse(any("setsid" in c for c in shell.calls))


class Detaching(unittest.TestCase):
    """What is started in the background must not hold the ssh call open (2026-12-22: 55 minutes)."""

    LAUNCH = re.compile(r"&& \{ setsid nohup .+ > (\S+) 2>&1 < /dev/null & \}$")

    def launches(self, shell):
        return [c for c in shell.calls if "setsid" in c]

    def test_the_route_keeper_and_the_ship_are_each_backgrounded_alone(self):
        shell = FakeShell()
        shell.exits["ship.log"] = ["", "EXIT=0"]  # not shipped yet, then the ship's own line
        shell.route_count = "1"
        config = {**CONFIG, "PILOT_KEEP_ROUTE": "/sim/*"}
        s = pilot_ship.Ship(shell, config, "main", "go", Path(tempfile.mkdtemp()), say=lambda line: None, sleep=lambda seconds: None)
        s.commit, s.running = COMMIT, RUNNING
        s.step_ship()
        keeper, ship_run = self.launches(shell)
        self.assertIn("keep_route.py", keeper)
        self.assertEqual(self.LAUNCH.search(keeper).group(1), "watch.log")
        self.assertIn("ship.py", ship_run)
        self.assertEqual(self.LAUNCH.search(ship_run).group(1), "ship.log")

    def test_the_drill_is_backgrounded_alone(self):
        shell = FakeShell()
        s = ship(shell)
        s.commit = COMMIT
        s.step_drill()
        (launch,) = self.launches(shell)
        self.assertEqual(self.LAUNCH.search(launch).group(1), "drill.log")

    def test_a_backgrounded_command_lets_the_shell_return_at_once(self):
        # A real shell, with stdout a pipe as it is over ssh. `setsid` is Linux only, so
        # a stand-in runs the command as it is.
        with tempfile.TemporaryDirectory() as folder:
            bin_dir = Path(folder) / "bin"
            bin_dir.mkdir()
            (bin_dir / "setsid").write_text('#!/bin/sh\nexec "$@"\n')
            (bin_dir / "setsid").chmod(0o755)
            env = {**os.environ, "PATH": f"{bin_dir}:{os.environ['PATH']}"}
            command = f"cd {folder} && : > done.log && " + pilot_ship.background("sh -c 'sleep 3; echo EXIT=0 >> done.log'", "out.log")
            began = time.monotonic()
            subprocess.run(["sh", "-c", command], capture_output=True, text=True, env=env, timeout=10, check=True)
            self.assertLess(time.monotonic() - began, 2)
            for _ in range(60):
                if "EXIT=0" in (Path(folder) / "done.log").read_text():
                    break
                time.sleep(0.1)
            self.assertIn("EXIT=0", (Path(folder) / "done.log").read_text())


class StageRelease(unittest.TestCase):
    def test_the_way_back_is_the_same_release_without_the_go_build(self):
        manifest = {"commit": COMMIT, "api_build": "go", "images": {"API_IMAGE": "a", "API_GO_IMAGE": "b", "PORTAL_IMAGE": "c"}}
        back = stage_release.way_back(manifest)
        self.assertEqual(back, {"commit": COMMIT, "images": {"API_IMAGE": "a", "PORTAL_IMAGE": "c"}})
        self.assertIn("api_build", manifest)  # the original is untouched

    def test_checks_come_from_the_release_running_now_go_folder_first(self):
        with tempfile.TemporaryDirectory() as folder:
            releases = Path(folder)
            for name in ("fd92597", "fd92597-go"):
                (releases / name).mkdir()
                (releases / name / "checks.json").write_text(name)
            self.assertEqual(stage_release.previous_checks(releases, RUNNING), releases / "fd92597-go" / "checks.json")
            (releases / "fd92597-go" / "checks.json").unlink()
            self.assertEqual(stage_release.previous_checks(releases, RUNNING), releases / "fd92597" / "checks.json")
            self.assertIsNone(stage_release.previous_checks(releases, "0000000" + "0" * 33))

    def test_only_a_go_folder_has_a_twin(self):
        self.assertEqual(stage_release.twin_directory(Path("/r/718d839-go")), Path("/r/718d839"))
        self.assertIsNone(stage_release.twin_directory(Path("/r/718d839")))

    def test_staging_a_go_release_makes_the_twin(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            private, release = root / "private", root / "private" / "releases" / "718d839-go"
            release.mkdir(parents=True)
            (private / "releases" / "fd92597-go").mkdir()
            (private / "releases" / "fd92597-go" / "checks.json").write_text('{"format": 1}')
            (private / "current-release.json").write_text(json.dumps({"commit": RUNNING}))
            (private / "application.env").write_text("A=1\n")
            manifest = {"commit": COMMIT, "api_build": "go", "images": {"API_IMAGE": "a", "API_GO_IMAGE": "b"}}
            for name in ("release.json", "release-origin.json"):
                (private / name).write_text(json.dumps(manifest))
            (release / "iot-os-source-718d839.tar.gz").write_text("archive")
            (release / "import.log").write_text("")

            def imported(argv, stdout, stderr):
                stdout.write("9 image manifests imported with their original immutable digests.\n")
                return unittest.mock.Mock(returncode=0)

            with unittest.mock.patch.object(stage_release.subprocess, "run", side_effect=imported):
                self.assertEqual(stage_release.main(["--release-dir", str(release), "--private", str(private)]), 0)

            self.assertEqual(json.loads((release / "release.json").read_text()), manifest)
            self.assertEqual((release / "checks.json").read_text(), '{"format": 1}')
            self.assertEqual(len(list(release.glob("before-*/application.env"))), 1)
            twin = release.with_name("718d839")
            self.assertNotIn("api_build", json.loads((twin / "release.json").read_text()))
            self.assertNotIn("API_GO_IMAGE", json.loads((twin / "release-origin.json").read_text())["images"])
            self.assertTrue((twin / "iot-os-source-718d839.tar.gz").is_file())
            self.assertEqual((twin / "checks.json").read_text(), '{"format": 1}')
            self.assertEqual(oct((twin / "release.json").stat().st_mode & 0o777), "0o600")

    def test_a_failed_import_stops_the_staging(self):
        with tempfile.TemporaryDirectory() as folder:
            private, release = Path(folder) / "private", Path(folder) / "private" / "releases" / "718d839"
            release.mkdir(parents=True)
            with unittest.mock.patch.object(stage_release.subprocess, "run", return_value=unittest.mock.Mock(returncode=1)):
                self.assertEqual(stage_release.main(["--release-dir", str(release), "--private", str(private)]), 1)
            self.assertFalse((release / "release.json").exists())


class KeepRoute(unittest.TestCase):
    ROUTE = "hooks.example.test {\n    @sim path /sim/*\n    handle @sim {\n        reverse_proxy sim:8097\n    }\n}\n"

    def test_the_route_is_put_back_only_when_it_is_missing(self):
        with tempfile.TemporaryDirectory() as folder:
            file, backup = Path(folder) / "webhooks.Caddyfile", Path(folder) / "backup"
            backup.write_text(self.ROUTE)
            file.write_text("hooks.example.test {\n}\n")
            self.assertTrue(keep_route.restore_if_missing(file, backup, "/sim/*"))
            self.assertEqual(file.read_text(), self.ROUTE)
            self.assertFalse(keep_route.restore_if_missing(file, backup, "/sim/*"))
            file.unlink()
            self.assertTrue(keep_route.restore_if_missing(file, backup, "/sim/*"))

    def test_it_restores_while_the_ship_runs_and_reloads_once_more_at_the_end(self):
        with tempfile.TemporaryDirectory() as folder:
            file, backup, log = Path(folder) / "webhooks.Caddyfile", Path(folder) / "backup", Path(folder) / "ship.log"
            backup.write_text(self.ROUTE)
            file.write_text(self.ROUTE)
            ticks = []

            def sleep(seconds):
                ticks.append(seconds)
                if len(ticks) == 1:
                    file.write_text("hooks.example.test {\n}\n")  # the ship renders the file without the route
                if len(ticks) == 3:
                    log.write_text("Shipped.\nEXIT=0\n")

            reloads = unittest.mock.Mock(return_value=True)
            out = keep_route.watch(file, backup, "/sim/*", log, reload=reloads, sleep=sleep)
            self.assertEqual(file.read_text(), self.ROUTE)
            self.assertIn("route put back (reload=ok)", out[0])
            self.assertIn("final reload=ok", out[-1])
            self.assertEqual(reloads.call_count, 2)

    def test_a_backup_without_the_marker_is_refused(self):
        with tempfile.TemporaryDirectory() as folder:
            backup = Path(folder) / "backup"
            backup.write_text("hooks.example.test {\n}\n")
            self.assertEqual(keep_route.main(["--file", str(Path(folder) / "f"), "--backup", str(backup), "--marker", "/sim/*", "--until", str(Path(folder) / "log")]), 2)


if __name__ == "__main__":
    unittest.main()
