"""The stack's lock, the rebuild command's decisions and the Claude Code hooks."""
from __future__ import annotations

import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import hooks  # noqa: E402
import rebuild_stack as rebuild  # noqa: E402
from stack_lock import NAME, Held, Lock, main_checkout, read_owner  # noqa: E402

HERE = Path(__file__).resolve().parent


def gone_pid() -> str:
    process = subprocess.Popen([sys.executable, "-c", ""])
    process.wait()
    return str(process.pid)


class Repository(unittest.TestCase):
    """A clone with an `origin`, as a session sees it."""

    def setUp(self):
        self.folder = Path(tempfile.mkdtemp()).resolve()
        self.addCleanup(shutil.rmtree, self.folder, ignore_errors=True)
        self.git(self.folder, "init", "-q", "-b", "main", "origin")
        self.origin = self.folder / "origin"
        self.commit(self.origin, "first")
        self.git(self.folder, "clone", "-q", str(self.origin), "clone")
        self.clone = self.folder / "clone"

    def git(self, where, *arguments):
        identity = ["-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"]
        return subprocess.run(["git", *identity, *arguments], cwd=where, check=True, capture_output=True, text=True).stdout.strip()

    def commit(self, where, message):
        self.git(where, "commit", "-q", "--allow-empty", "-m", message)

    def hold(self, **owner):
        lock = self.clone / ".local" / NAME
        lock.mkdir(parents=True)
        (lock / "owner").write_text("".join(f"{key}: {value}\n" for key, value in owner.items()))
        return lock


class LockTest(Repository):
    def lock(self, session="mine"):
        return Lock(self.clone, ["portal"], self.clone, session)

    def test_it_is_held_inside_and_gone_after(self):
        with self.lock() as lock:
            self.assertEqual("mine", read_owner(lock.path)["session"])
            with self.assertRaises(Held) as held, self.lock("other"):
                pass
            self.assertIn("session mine", str(held.exception))
        self.assertIsNone(read_owner(lock.path))

    def test_it_goes_when_the_work_fails(self):
        with self.assertRaises(ValueError), self.lock() as lock:
            raise ValueError
        self.assertFalse(lock.path.exists())

    def test_a_dead_holder_is_replaced_and_an_unknown_one_is_not(self):
        path = self.hold(session="other", pid=gone_pid())
        with self.lock():
            self.assertEqual("mine", read_owner(path)["session"])
        self.hold(services="portal")
        with self.assertRaises(Held), self.lock():
            pass

    def test_it_leaves_a_lock_that_is_no_longer_its_own(self):
        with self.lock() as lock:
            (lock.path / "owner").write_text("session: other\n")
        self.assertTrue(lock.path.exists())

    def test_worktrees_share_the_main_checkouts_lock(self):
        self.git(self.clone, "worktree", "add", "-q", "-b", "side", "../side")
        self.assertEqual(self.clone, main_checkout(self.folder / "side"))


class DecisionsTest(unittest.TestCase):
    API = {"image": "iot-os-dev-api", "build": {"target": "api"}, "restart": "unless-stopped"}
    CONFIG = {
        "services": {
            "adapter-worker": API,
            "api": API,
            "api-migrate": {**API, "restart": "no"},
            "portal": {"build": {}, "restart": "unless-stopped"},
            "adapter-manager": {"build": {}, "restart": "unless-stopped"},
            "adapter-runtime-image": {"image": "adapter-runtime:local", "build": {}},
            "nats": {"image": "nats", "restart": "unless-stopped"},
        }
    }

    def test_api_means_everything_on_its_image_built_once(self):
        wanted = rebuild.expand(["api", "portal"], self.CONFIG)
        self.assertEqual(["api", "adapter-worker", "portal"], wanted)
        self.assertEqual(["api", "portal"], rebuild.builds(wanted, self.CONFIG, "iot-os-dev"))

    def test_the_adapter_manager_brings_its_runtime_image(self):
        self.assertEqual(["adapter-manager", "adapter-runtime-image"], rebuild.builds(["adapter-manager"], self.CONFIG, "p"))

    def test_what_cannot_be_rebuilt_is_refused(self):
        for name in ("nats", "adapter-runtime-image", "nothing"):
            with self.subTest(name), self.assertRaises(rebuild.Stop):
                rebuild.expand([name], self.CONFIG)

    def test_changed_settings_are_named_without_values(self):
        container = {"Config": {"Env": ["PATH=/bin", "NAME=Example", "KEY=secret", "OLD=1"]}}
        service = {"environment": {"NAME": "", "KEY": "secret", "NEW": None}}
        self.assertEqual(["NAME", "NEW", "OLD"], rebuild.changed_settings(container, ["PATH=/bin"], service))

    def test_migrations(self):
        known = ["baseline", "2026_12_23_000100_first", "2026_12_31_000200_analytics"]
        applied = ["2026_12_01_000100_in_the_baseline", "2026_12_23_000100_first", "2026_12_30_000300_analytics", "2027_01_01_000100_newer"]
        self.assertEqual(["2027_01_01_000100_newer"], rebuild.unknown_migrations(applied, known))
        self.assertEqual(["2026_12_31_000200_analytics"], rebuild.pending_migrations(applied, known))

    def test_work_that_would_be_lost(self):
        last = {"tree": "/a", "commit": "abcdef1234", "snapshot": "5a9", "branch": "feat/x", "time": "now", "uncommitted": "spec 053"}
        asked = []
        self.assertIsNone(rebuild.lost_work(None, "/b", lambda _: ["x"]))
        self.assertIsNone(rebuild.lost_work(last, "/a", lambda _: ["x"]), "the same checkout again")
        self.assertIsNone(rebuild.lost_work(last, "/b", lambda built: asked.append(built) or []))
        self.assertEqual(["5a9"], asked)
        reason = rebuild.lost_work(last, "/b", lambda _: list("abcdefg"))
        self.assertIn("spec 053. Not in this checkout: a, b, c, d, e and 2 more files", reason)
        self.assertIn("does not have", rebuild.lost_work(last, "/b", lambda _: None))
        del last["snapshot"]
        self.assertIn("No snapshot", rebuild.lost_work(last, "/b", lambda _: []), "written before snapshots")


class SnapshotTest(Repository):
    def setUp(self):
        super().setUp()
        self.save("first", app="1\n2\n3\n4\n5\n6\n7\n")
        self.git(self.clone, "worktree", "add", "-q", "-b", "feat/x", "../side")
        self.side = self.folder / "side"

    def write(self, where, **files):
        (where / "apps").mkdir(exist_ok=True)
        for name, text in files.items():
            (where / "apps" / name).write_text(text)

    def save(self, message, where=None, **files):
        self.write(where or self.clone, **files)
        self.git(where or self.clone, "add", "-A")
        self.commit(where or self.clone, message)

    def missing(self, built):
        return rebuild.missing_work(self.clone, rebuild.snapshot(self.clone), built)

    def test_it_holds_uncommitted_and_new_files_and_changes_nothing(self):
        self.write(self.side, app="changed", new="new")
        before = self.git(self.side, "status", "--porcelain"), self.git(self.side, "rev-parse", "HEAD")
        built = rebuild.snapshot(self.side)
        self.assertEqual(before, (self.git(self.side, "status", "--porcelain"), self.git(self.side, "rev-parse", "HEAD")))
        self.assertEqual(["apps/app", "apps/new"], self.missing(built))
        self.assertEqual(self.git(self.clone, "rev-parse", "HEAD"), rebuild.snapshot(self.clone), "a clean checkout is its commit")

    def test_a_checkout_that_joins_the_work_has_it(self):
        self.write(self.side, app="ONE\n2\n3\n4\n5\n6\n7\n", new="new")
        built = rebuild.snapshot(self.side)
        self.write(self.clone, app="1\n2\n3\n4\n5\n6\nSEVEN\n")
        self.assertEqual(["apps/app", "apps/new"], self.missing(built))
        self.write(self.clone, app="ONE\n2\n3\n4\n5\n6\nSEVEN\n", new="new")
        self.assertEqual([], self.missing(built))

    def test_a_squash_merged_branch_is_there(self):
        self.save("one", self.side, new="one")
        self.save("two", self.side, new="two")
        built = rebuild.snapshot(self.side)
        self.assertEqual(["apps/new"], self.missing(built))
        self.git(self.clone, "merge", "-q", "--squash", "feat/x")
        self.commit(self.clone, "squashed")
        self.assertEqual([], self.missing(built))

    def test_a_conflict_is_lost_work(self):
        self.write(self.side, app="theirs")
        built = rebuild.snapshot(self.side)
        self.save("ours", app="ours")
        self.assertEqual(["apps/app"], self.missing(built))

    def test_a_lock_file_counts_unless_it_conflicts(self):
        self.write(self.side, **{"go.sum": "theirs"})
        built = rebuild.snapshot(self.side)
        self.assertEqual(["apps/go.sum"], self.missing(built))
        self.write(self.clone, **{"go.sum": "ours"})
        self.assertEqual([], self.missing(built))

    def test_documents_do_not_count_and_an_unknown_commit_does(self):
        (self.side / "docs").mkdir()
        (self.side / "docs" / "x.md").write_text("x")
        (self.side / "NOTES.md").write_text("x")
        self.assertEqual([], self.missing(rebuild.snapshot(self.side)))
        self.assertIsNone(self.missing("0" * 40))


class HooksTest(Repository):
    def call(self, name, **event):
        done = subprocess.run(
            [sys.executable, str(HERE / "hooks.py"), name],
            input=json.dumps({"cwd": str(self.clone), "session_id": "mine", **event}),
            capture_output=True,
            text=True,
        )
        self.assertEqual(0, done.returncode, done.stderr)
        self.assertEqual("", done.stderr)
        return json.loads(done.stdout)["hookSpecificOutput"] if done.stdout else None

    def bash(self, command):
        return self.call("guard-stack", tool_input={"command": command})

    def test_an_up_to_date_checkout_starts_quietly(self):
        self.assertIsNone(self.call("session-start"))

    def test_an_old_main_is_named_even_before_a_fetch(self):
        self.commit(self.origin, "second")
        self.assertIn("1 commits behind", self.call("session-start")["additionalContext"])
        (self.clone / "draft").write_text("x")
        self.assertIn("never discard", self.call("session-start")["additionalContext"])

    def test_a_branch_is_named_only_when_far_behind(self):
        self.git(self.clone, "switch", "-q", "-c", "feat/x")
        self.commit(self.origin, "second")
        self.assertIsNone(self.call("session-start"))
        self.assertIsNotNone(hooks.behind_message("feat/x", hooks.FAR_BEHIND, False))

    def test_a_rebuild_is_refused_only_while_another_session_holds_the_lock(self):
        up = "rtk proxy docker compose --env-file .env -f a.yml up -d --build portal"
        self.assertIsNone(self.bash(up))
        lock = self.hold(session="other", pid=os.getpid())
        self.assertEqual("deny", self.bash(up)["permissionDecision"])
        self.assertIn("rebuilt by session other", self.call("session-start")["additionalContext"])
        (lock / "owner").write_text("session: mine\n")
        self.assertIsNone(self.bash(up))
        (lock / "owner").write_text(f"session: other\npid: {gone_pid()}\n")
        self.assertIsNone(self.bash(up))

    def test_which_commands_change_the_stack(self):
        for command in ("docker compose up -d", "docker-compose -f x.yml restart api", "./taskw devices:up", "docker volume prune -f", f"rm -rf .local/{NAME}", "git pull && docker compose build api"):
            self.assertTrue(hooks.CHANGES_STACK.search(command), command)
        for command in ("docker compose ps", "docker compose logs -f api", "docker ps; echo up", "./taskw devices:test", f"cat .local/{NAME}/owner"):
            self.assertFalse(hooks.CHANGES_STACK.search(command), command)

    @unittest.skipUnless(shutil.which("go"), "needs Go")
    def test_go_files_are_formatted(self):
        (self.clone / "go.mod").write_text("module example.com/x\n")
        file = self.clone / "x.go"
        file.write_text("package x\nvar  a=1\n")
        self.assertIsNone(self.call("format-go", tool_input={"file_path": str(file)}))
        self.assertEqual("package x\n\nvar a = 1\n", file.read_text())
        file.write_text("package x\nvar (\n")
        self.assertIn("could not format", self.call("format-go", tool_input={"file_path": str(file)})["additionalContext"])

    def test_bad_input_never_stops_a_session(self):
        done = subprocess.run([sys.executable, str(HERE / "hooks.py"), "guard-stack"], input="not json", capture_output=True, text=True)
        self.assertEqual((0, ""), (done.returncode, done.stdout))


if __name__ == "__main__":
    unittest.main()
