import { describe, expect, it } from "vitest";
import { canAcknowledge, conditionNow, initialChime, nextChime, notificationNames, pollInterval } from "./model";

// UUIDv7 ids in time order.
const [first, second, third] = [
  "01a189aa-ed94-7397-87c2-9bfd735e55e4",
  "01a189aa-f979-70d9-aafd-8949bc3c3e8e",
  "01a189ab-0941-73b9-9bc4-c6e8ad890a47",
];

describe("the alert chime", () => {
  it("never chimes for the backlog on the first summary", () => {
    expect(nextChime(initialChime, { newest_unread_activation_id: second })).toEqual({
      state: { started: true, baseline: second },
      chime: null,
    });
    expect(nextChime(initialChime, { newest_unread_activation_id: null }).chime).toBeNull();
  });

  it("chimes once for a newer activation and moves the baseline forward", () => {
    const loaded = nextChime(initialChime, { newest_unread_activation_id: first }).state;
    const arrived = nextChime(loaded, { newest_unread_activation_id: third });
    expect(arrived).toEqual({ state: { started: true, baseline: third }, chime: third });
    expect(nextChime(arrived.state, { newest_unread_activation_id: third }).chime).toBeNull();
  });

  it("chimes when the first activation arrives on an empty bell", () => {
    const empty = nextChime(initialChime, { newest_unread_activation_id: null }).state;
    expect(nextChime(empty, { newest_unread_activation_id: first }).chime).toBe(first);
  });

  it("stays quiet when the newest unread activation is older, equal or gone", () => {
    const seen = nextChime(initialChime, { newest_unread_activation_id: second }).state;
    expect(nextChime(seen, { newest_unread_activation_id: first })).toEqual({ state: seen, chime: null });
    expect(nextChime(seen, { newest_unread_activation_id: second }).chime).toBeNull();
    expect(nextChime(seen, { newest_unread_activation_id: null })).toEqual({ state: seen, chime: null });
  });

  it("polls every 15 s while visible and every 60 s while hidden", () => {
    expect(pollInterval("visible")).toBe(15_000);
    expect(pollInterval("hidden")).toBe(60_000);
  });
});

describe("notification names", () => {
  const device = { uuid: "c0000000-0000-4000-8000-000000000001", name: "Freezer 2" };

  it("names an automation alert by its automation and device", () => {
    expect(
      notificationNames({ kind: "workflow", subject: null, workflow: { uuid: "b0000000-0000-4000-8000-000000000001", name: "Cold room door open" }, device }),
    ).toEqual({ title: "Cold room door open", device: "Freezer 2" });
  });

  it("names a connectivity alert by its kind and subject, without repeating the device", () => {
    expect(notificationNames({ kind: "device_offline", subject: { type: "device", ...device }, workflow: null, device })).toEqual({
      title: "Device offline · Freezer 2",
    });
    expect(
      notificationNames({ kind: "gateway_offline", subject: { type: "gateway", uuid: device.uuid, name: "Line 2 gateway" }, workflow: null, device: null }),
    ).toEqual({ title: "Gateway offline · Line 2 gateway" });
  });
});

describe("acknowledging from the bell", () => {
  const waiting = {
    transition: "activated" as const,
    alert: { uuid: "a", episode: 1, condition: "active" as const, acknowledged_at: null, may_acknowledge: true },
  };

  it("offers it while the alert is active and waits for somebody", () => {
    expect([conditionNow(waiting), canAcknowledge(waiting)]).toEqual(["Still active", true]);
  });

  it("does not once somebody has it, it cleared, or it is not yours to acknowledge", () => {
    const taken = { ...waiting, alert: { ...waiting.alert, acknowledged_at: "2026-12-29T02:14:03Z" } };
    const cleared = { ...waiting, alert: { ...waiting.alert, condition: "cleared" as const } };
    const refused = { ...waiting, alert: { ...waiting.alert, may_acknowledge: false } };
    expect([taken, cleared, refused].map(conditionNow)).toEqual(["Still active, acknowledged", "Cleared since", "Still active"]);
    expect([taken, cleared, refused].map(canAcknowledge)).toEqual([false, false, false]);
  });

  it("says nothing more of a notification that an alert cleared", () => {
    const clear = { ...waiting, transition: "cleared" as const };
    expect([conditionNow(clear), canAcknowledge(clear)]).toEqual([undefined, false]);
  });
});
