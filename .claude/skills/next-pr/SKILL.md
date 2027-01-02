---
name: next-pr
description: Build the next pull request of a spec from start to finish - pick it from tasks.md, branch from current main in a fresh worktree, implement, test, review, verify in the running application and open the pull request. Use when asked to continue a spec, do the next piece, or build the next pull request.
argument-hint: "[spec number]"
---

# Build the next pull request of a spec

One run is one pull request. It ends with an open pull request and a short report; it does
not merge, release or start another one unless the user asked for that.

## 1. Pick the piece

1. `git fetch origin main`, then read the spec from `origin/main`, not from an old checkout.
   Without a spec number, list the specs with open tasks and ask which one. Do not guess
   from the numbers: some old specs were finished without ticking their tasks.
2. Read `plan.md`, `tasks.md` and the order and dependencies at the end of `tasks.md`. The
   next piece is the first pull request it names whose tasks are open and whose
   dependencies are on main.
3. Check that nobody has it already: `gh pr list`, `git worktree list`, and remote branches
   with the spec's number. A worktree with uncommitted changes for it is somebody's work:
   tell the user and continue there only if they say so.
4. Stop and ask when the piece waits for a decision, an account or a key, or when the code
   no longer fits the plan. A changed decision needs a new ADR.

Say in two sentences which pull request it is and what it will let people do.

## 2. Branch

A new worktree from `origin/main`, never from another open pull request: a stacked one
does not reach main. Dependent pieces wait until the one before is merged, or go into one
pull request with a commit each.

## 3. Build

- Follow [speckit-implement](../speckit-implement/SKILL.md) for this pull request's tasks
  only. Tests first where the tasks say so, and tick each task as it is done.
- Update the docs its behaviour changes in the same pull request. Add to
  [gotchas](../../../docs/dev/gotchas.md) when something surprised you.
- Leave unrelated fixes out and name them in the report.

## 4. Check

In this order, and again from the top after a fix:

1. The suites of [pr-gate](../pr-gate/SKILL.md), section 3.
2. A review of the whole diff for bugs, and for security when it touches sign-in,
   permissions, tenant scoping or input from outside. Fix what is real.
3. Run it: [rebuild-stack](../rebuild-stack/SKILL.md), then use the change as a person
   would and walk the spec's independent test for this piece. For UI, look at screenshots
   in light, dark and at phone width, and compare them with the
   [design system](../../../docs/dev/design-system.md).

What could not be checked is said in the pull request, never left out.

## 5. Open it

Push and open it as [pr-gate](../pr-gate/SKILL.md) says, based on `main`. The description
says what people can do now, how it was checked, what was not, and migrations or settings a
release needs. Add what the release must contain to `deploy/release/checks.json`.

Report to the user: the link, what changed in a few words, anything they must decide, and
which piece comes next.
