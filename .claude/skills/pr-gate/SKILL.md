---
name: pr-gate
description: The gate every pull request in this repository goes through before it is pushed or merged. It sorts the change by the CI jobs it will run (a Go-only change skips the PHP suite), runs those suites locally, and holds the merge until every required check passes. Use before each push to a pull request branch, before opening a pull request, and before merging one.
---

# Pull request gate

CI decides which jobs a change runs from the files it touches
(`.github/workflows/ci.yml`). This gate runs the same suites locally first, so a push
is never the first run. It also keeps a change inside the gate its title promises.

## 1. Sort the change

Compare the branch with main, not with its last push:

```bash
rtk proxy git fetch origin main
git diff --name-only origin/main...HEAD
```

The source of truth is `tooling/ci/changed_areas.py`, which the `changes` job of
`.github/workflows/ci.yml` runs on every pull request. Ask it which jobs this change runs
rather than reading the rules from this file:

```bash
git diff --name-only origin/main...HEAD | python3 tooling/ci/changed_areas.py --event pull_request
```

- An area that prints `false` is skipped in CI, and its required check passes as
  skipped. `api=false` skips the 19-minute PHP suite (a Go-only change does).
- A path it does not know, `contracts/**`, the root toolchain files and `ci.yml`
  itself run everything.
- `API (Go)` has its own filter, the `api-go-changes` job.

## 2. Keep the change in its gate

- A Go port that finds a PHP bug may fix it in the same pull request, with a PHP test
  that fails without the fix. Say so in the description: the change is then "PHP
  touched", and the PHP suite runs.
- Leave unrelated PHP edits out of a Go-only change: a stray file costs every later
  push the PHP suite. Move them to their own pull request.
- Never commit `apps/api-go/internal/buildinfo/buildinfo.json`, `go.work.sum` or
  `.claude/launch.json`.

## 3. Run what CI will run, locally

Run every row that applies to the sorted change. Fix what fails before pushing.

| Change touches | Run locally |
|---|---|
| `apps/api-go/**`, `tooling/api-go/**` | From `apps/api-go` with `GOWORK=off`: `gofmt -l .` prints nothing, `go vet ./...`, `go test ./...` against a fresh template (`./tooling/api-go/prepare-test-db --force` after any recorder or migration change), then `node tooling/api-conformance.mjs --report --against origin/main --allow-behind`. A new operation goes in `conformance/ported.json` with the hash from `node tooling/api-conformance.mjs --hash <id>` |
| `apps/api/**` | From `apps/api`: `vendor/bin/pint --test`, the touched tests on PostgreSQL (a database whose name ends in `_test`; never SQLite), `php artisan contract:export --check`, and `php artisan agents:tools --check` when tools changed. Run the whole suite when shared code moved |
| `contracts/**` | `php artisan contract:export --check` and `php artisan contract:check --base=origin/main` |
| `services/runtime/**` | `gofmt` and `go test ./...` from `services/runtime` |
| `apps/portal/**`, `apps/admin/**`, `packages/**` | `pnpm --filter @iot-os/portal lint` (and admin), plus the unit tests of the touched package |
| `services/adapters/**`, `tooling/**/*.py` | that job's tests |
| any `*.md` (docs, specs, skills) | `python3 tooling/docs/check_links.py`: a relative link must resolve from where its file sits, including in a copied skill |

A change that the running application serves also goes through
[local-container-verification](../../../.agents/skills/local-container-verification/SKILL.md).

## 4. Push, then merge only when green

- Check that the pull request is open before you commit and push, in one `if` block.
  Then push with `rtk proxy git push` and confirm with `git ls-remote`.
- Merge only when every check has passed or was skipped by its gate, `API (Go)`
  included:
  `gh pr checks <n> -R Elwids-tech/iot-os`.
  A known flaky job (the mocked end-to-end one) gets one rerun before it is
  treated as a real failure.
- Merge with `gh pr merge <n> -R Elwids-tech/iot-os --squash`. Then merge main into
  branches that build on it. Do not rebase or force-push them.
