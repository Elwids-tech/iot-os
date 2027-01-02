# Developer Tooling

`bootstrap` installs the pinned Task binary into `.tools/bin`, creates `.env` only when absent, and runs the environment doctor. It does not install global language runtimes or overwrite developer configuration.

`doctor` treats Docker and the repository-local Task binary as initial requirements. Local Node, pnpm and Go installations are reported for convenience; pinned container and CI toolchains will remain authoritative.

`versions.env` records the pinned application toolchain and the Docker versions the setup was verified with.

`taskw` at the repository root always prefers the pinned local Task binary.

`claim-api-database` runs before `./taskw stack:up` and `devices:up`; it matters only for a database the PHP application left ([local setup](../docs/dev/local-setup.md#a-database-the-php-application-left)). `api-go/` holds the API's pre-build step, its database role and its test database's script; `api-conformance.mjs` and `contracts/check-openapi.mjs` check the API and its contract ([testing](../docs/dev/testing.md#the-api)).

`dev/` holds what coding sessions share: `rebuild_stack.py` and its lock
([rebuild one service](../docs/dev/local-setup.md#rebuild-one-service)), and the Claude Code
hooks that `.claude/settings.json` runs ([hooks.py](dev/hooks.py)): a warning when a
checkout is behind main, a refusal to touch containers while another session rebuilds, and
`gofmt` after an edit.

Everything else here is described in the docs: test harnesses (`test-*.mjs`) and
verification scripts (`verify-*`), the contract checker's tests (`contracts/`) and the
documentation link checker (`docs/`) in
[testing](../docs/dev/testing.md);
`simulators/` (the building management simulator `bms_server.py` among them), `analytics/` (what stands in for PostHog), `setup-fire-watch-demo.mjs` and `setup-twin-demo.mjs` in [simulators and fixtures](../docs/dev/simulators-and-fixtures.md);
`hardware/` (the Waveshare board's bridge, setup and tests) in [hardware](../docs/hardware/waveshare-audio-board.md); `firmware/` (the ESP32
starter builds that CI runs) in [embedded SDK](../docs/features/embedded-sdk.md#firmware-starters); `release/` in
[release](../docs/ops/release.md); `monitoring/` in [monitoring](../docs/ops/monitoring.md).
