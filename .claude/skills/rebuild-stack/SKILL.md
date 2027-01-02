---
name: rebuild-stack
description: Rebuild services of the shared local stack with one safe command that takes the lock, keeps the stack's settings, runs pending migrations and records what was built. Use whenever a change has to run in the local containers, before any docker compose up or build on this stack, and to see what the stack runs now.
argument-hint: "[services]"
---

# Rebuild the local stack

Every session and worktree on this machine shares one stack. Use the command, not
`docker compose up --build` by hand: run it from the checkout that has the change.

```bash
python3 tooling/dev/rebuild_stack.py --plan portal   # says what would happen, changes nothing
python3 tooling/dev/rebuild_stack.py portal          # builds, recreates, waits until it runs
```

Pick the services with [the table](../../../docs/dev/local-setup.md#rebuild-one-service);
`api` stands for every service on the API's image. A build takes minutes: run it in the
background and go on with other work.

## When it refuses

| It says | Do |
| --- | --- |
| The stack is being rebuilt by somebody | Work on something else and try again. Never remove the lock of a session that may be alive; ask the user when it looks abandoned |
| Settings would change | Somebody started the stack with settings from their shell. Put the running values in `.local/stack.env` of the main checkout. Use `--accept-settings` only when your change is the reason |
| Work would leave the running stack | Another session's work is being tried there, and it names the files. Merge main into your branch. For work that is not on main, build a throwaway worktree that joins both, with `--note` saying what it holds: the command compares contents and accepts it. It still refuses where the two change the same lines; use `--replace-build` only after checking that the named files hold both, or when the user agrees |
| The database has run migrations this checkout does not have | Merge main into your branch. An older API on a newer database fails |
| Less than 8 GB free | Ask the user before deleting anything. A full disk has crashed the shared database |

## After it

1. Check the change in the running application, as
   [local-container-verification](../../../.agents/skills/local-container-verification/SKILL.md) says.
2. Keep the way back it printed. `<image>:previous` is what ran before this checkout's work.

What every service was last built from is in `.local/stack-builds.jsonl` of the main
checkout, newest last. Never run `docker compose down -v` or `demo:seed` to fix a stack.
