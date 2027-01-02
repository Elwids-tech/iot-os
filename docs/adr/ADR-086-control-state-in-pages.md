# ADR-086: The Runtime Reads the Control State in Pages

**Status:** Proposed
**Date:** 2027-01-02
**Amends:** [ADR-014](ADR-014-control-plane-data-plane-http-integration.md)
**Relates to:** [ADR-027](ADR-027-adapter-fed-activation-and-applied-generation.md), [ADR-046](ADR-046-runtime-takeover-then-shards.md)

## Context

The runtime asks the API for `GET /api/internal/devices/state` at startup, every 30 seconds,
on `connection.changed.v1` and for the daily cleanup. One answer held every device of every
organization with its definition twice, as `desired` and as `applied`, and the runtime read at
most 32 MiB of it. With about 4,500 active devices the answer passed that: the runtime could
not start, a running one stopped seeing changes, and the log said `unexpected EOF`.

Reading more would not have helped. At 20,000 devices the answer was 238 MB, and the API and
the runtime each needed 1.6 GB for it, twice a minute. A release gives them 768 MB and 256 MB.

The runtime uses almost none of it. It acts on the definition of a device that is `pending`
and on no other: what it applied, it saved itself. It never read `applied`.

## Decision

- **The state comes in pages.** `GET /state?after=<number>` answers with the devices that
  follow that number, in the order of their database ids, and `next`, the number to ask with
  for the page after, or null (`internal.control-state-page.v1`). The first page also carries
  the broker connections and every organization's retention.
- **The API decides where a page ends**: at 1,000 devices, or once the definitions and births
  of its pending devices pass 2 MiB. A page therefore stays small when every device is
  pending at once, and when profiles are large.
- **A page carries a definition for pending devices only**, and never `applied`.
- **The runtime applies each page before it asks for the next**, and keeps none.
- **Without `after` the answer is what it was.** A release replaces the API and the runtime one
  after the other, so an older runtime gets the whole document from a newer API, and a newer
  runtime takes an older API's answer, which ignores `after` and names no `next`, as one page.
- **The 32 MiB limit stays**, as a guard, and an answer over it is logged as such.
- **Devices of one profile share its text in the runtime's memory.** With a copy each, 20,000
  devices did not fit in the runtime's 256 MB even with pages.

## Alternatives

- *Leave out `desired` where it equals `applied`.* Halves the answer and moves the limit to
  about 9,000 devices.
- *Name each definition once.* Definitions carry the device's own identities and mappings, so
  no two are equal; only the profile's text is. It would change the contract more, for
  definitions the runtime does not read.
- *Send only what changed since a generation.* The least traffic, and the next step if the
  poll becomes a cost ([roadmap](../roadmap.md#next)). It needs a change number across devices,
  settings and connections, and a way to notice what was missed. The full read, now 0.4 MB for
  every 1,000 devices, is what makes a missed message harmless.

## Consequences

- The cost still grows with the devices, at 380 bytes each instead of 12 kB. The
  [measurements](../dev/runtime.md#reading-the-control-state) are in the runtime's page.
- The pages are not one snapshot. Each device is fenced by its own generation, so a change
  between two pages is applied by its message or by the next read.
- A page that fails leaves those before it applied. The next read starts again from the first.
- The whole document has to stay until no runtime from before the pages can meet a newer API.
- A device that is pending must always say what it is to run: the runtime takes a missing
  `desired` as an order to stop it. The API answers with an error rather than leave it out.
