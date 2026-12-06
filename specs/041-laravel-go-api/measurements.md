# Measurements: the first slice (spec 041)

Written by `tooling/measure-api.mjs --write` (T040). Each dated section replaces the one
of the same day; older ones stay.

## 2026-12-06

16 clients for 20 s per read after 3 s of warm-up, each target capped at 4 CPUs
(nginx beside php-fpm gets one more), on the local dev stack's database and runtime,
signed in as a seeded member; the load runs in a container on the same network.
Memory is the target's containers together: at rest before the first read, and the
highest while each read ran.

| Read | Target | req/s | p50 ms | p99 ms | Failed | Memory at rest MiB | Peak MiB |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `/api/v1/me` | php | 119 | 127.3 | 237 | 0 | 79 | 173 |
| `/api/v1/me` | octane | 219 | 72.2 | 118.5 | 0 | 221 | 319 |
| `/api/v1/me` | go | 3266 | 4.6 | 9.7 | 0 | 7 | 19 |
| Device list (first page) | php | 68 | 220.2 | 529.3 | 0 | 79 | 215 |
| Device list (first page) | octane | 106 | 150 | 228 | 0 | 221 | 271 |
| Device list (first page) | go | 731 | 21.6 | 29.7 | 0 | 7 | 24 |
| Device latest measurement | php | 165 | 93.2 | 216.9 | 0 | 79 | 198 |
| Device latest measurement | octane | 522 | 26.9 | 59 | 0 | 221 | 278 |
| Device latest measurement | go | 1762 | 8.9 | 13.5 | 0 | 7 | 23 |
| Dashboard show | php | 180 | 86.3 | 192.1 | 0 | 79 | 199 |
| Dashboard show | octane | 615 | 24 | 57.3 | 0 | 221 | 240 |
| Dashboard show | go | 1876 | 8.2 | 14.7 | 0 | 7 | 25 |

Go against Octane, requests per second: `/api/v1/me` 14.9×, Device list (first page) 6.9×, Device latest measurement 3.4×, Dashboard show 3.1×.

**SC-005 is met**: the Go build serves at least twice Octane's requests per second on every read, with no failed requests.

<!-- notes -->

### How far to trust it

- One run on a laptop's Docker VM (12 CPUs), not a server. The targets ran one after
  another against the same database and runtime, so they shared the same data, not the
  same moment. Octane's figures are 1–23% below ADR-038's 2026-11-08 bench (`me` 219
  against 284 req/s, device list 106 against 135 on a larger organization, latest 522
  against 631, dashboard 615 against 623), so this run does not flatter the Go build.
- php-fpm runs the release pool as shipped (dynamic, up to 24 children), Octane 8
  workers as ADR-038 proposes, Go its own scheduler under the same 4-CPU cap.
- The load generator is one Node process: on `/api/v1/me` it may be what stops the Go
  build at 3,266 req/s, so that ratio is a floor.
- The Go build keeps its sessions in the database, the PHP builds in files, as each
  runs on the stack.

### The first slice in the portal on the Go build (T041)

Signed in as the seeded Acme member on a stack switched to the Go build:

- **Sign-in, the device list**: work. The list showed the organization's devices with
  status and last seen.
- **A device page**: says "not available in this build". It asks for
  `device.show`, which no task of the first slice ports.
- **A dashboard page**: opens, with its name, panels and time range (`dashboard.show`
  200); each panel's data needs `measurements/history` and the alert limits, which
  answer 501, so the panels say the operation is not available in this build.
- Around every page, the portal also asks for the organization's context, overview,
  runtime status, alert and ticket summaries and the dashboard list: 501 on this build.

So the slice's four reads work in the portal, but a person cannot yet use a device
or a dashboard page on the Go build: each needs reads this phase did not port.

### Isolation (SC-006)

`tooling/verify-api-isolation.mjs --requests 10000` on the same stack: 0 of 10,000
cross-organization requests answered on the PHP build and 0 of 10,000 on the Go
build (spec 041 tasks, pull request 3d).

### Verdict for the owner (T042)

SC-005 is met on every read of the first slice, by 3.1× to 14.9× Octane's requests per
second, in about a tenth of its memory, with no failed requests; SC-006 holds. SC-004 is
met for the four reads but not for whole pages: the device and dashboard pages need
`device.show`, `measurements/history` and the alert limits first. Phase 4 starts only on
the owner's word.

The owner's answer, 2026-12-06: go. Phase 4 starts.
