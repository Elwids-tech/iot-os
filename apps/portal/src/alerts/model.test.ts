import { describe, expect, it } from "vitest";
import type { Alert, AlertTrigger, ConnectivityAlert } from "@iot-os/api-client";
import {
  alertCause,
  alertCondition,
  alertDuration,
  alertQuery,
  alertSpan,
  alertTitle,
  byDay,
  conditionOf,
  eventSourceLabel,
  eventSources,
  eventState,
  isAlertId,
  kindsOf,
  legacyNotificationPath,
  limitText,
  mayAcknowledge,
  mayAcknowledgeRow,
  readingText,
  sameSubject,
  sourceKey,
  subjectQuery,
  thresholdSource,
  thresholdText,
  offlineText,
  triggerLimit,
  triggerSentence,
  viewOf,
  waiting,
  withView,
} from "./model";

describe("Alert presentation", () => {
  it("names the source once, without repeating a device the workflow name already carries", () => {
    expect(
      alertTitle({
        kind: "workflow",
        workflow_name: "GPS Demo Boundary — GPS Demo Tracker 3",
        device_name: "GPS Demo Tracker 3",
      }),
    ).toBe("GPS Demo Boundary — GPS Demo Tracker 3");
    expect(
      alertTitle({ kind: "workflow", workflow_name: "Phase voltage band", device_name: "Energy meter" }),
    ).toBe("Phase voltage band — Energy meter");
    expect(alertTitle({ kind: "workflow", workflow_name: "Phase voltage band", device_name: null })).toBe(
      "Phase voltage band",
    );
  });
  it("reads how long an alert has been active or took to clear", () => {
    const now = Date.parse("2026-10-09T12:00:00Z");
    expect(
      alertDuration({ activated_at: "2026-10-04T12:00:00Z", cleared_at: null }, now),
    ).toBe("Active for 5 d");
    expect(
      alertDuration(
        { activated_at: "2026-10-09T10:00:00Z", cleared_at: "2026-10-09T10:04:30Z" },
        now,
      ),
    ).toBe("Cleared after 4 min");
    expect(alertDuration({ activated_at: null, cleared_at: "2026-10-09T10:00:00Z" })).toBe(
      "Cleared",
    );
  });
});

describe("Alert list filters", () => {
  it("defaults to active alerts and keeps all explicit in the URL only", () => {
    expect(conditionOf(new URLSearchParams())).toBe("active");
    expect(conditionOf(new URLSearchParams("condition=cleared"))).toBe("cleared");
    expect(alertQuery(new URLSearchParams("view=individual&device=d1")).toString()).toBe(
      "device=d1&condition=active",
    );
    expect(alertQuery(new URLSearchParams("condition=all&page=2")).toString()).toBe("page=2");
    // A place filter reaches the API as entity_uuid, which covers the branch (spec 009).
    expect(alertQuery(new URLSearchParams("entity=e1")).toString()).toBe("condition=active&entity_uuid=e1");
  });
  it("treats only a UUID path segment as an alert id", () => {
    expect(isAlertId("0f8fad5b-d9cb-469f-a165-70867728950e")).toBe(true);
    expect(isAlertId("0F8FAD5B-D9CB-469F-A165-70867728950E")).toBe(true);
    expect(isAlertId("settings")).toBe(false);
    expect(isAlertId("0f8fad5b-d9cb-469f-a165-70867728950e-x")).toBe(false);
  });
  it("sends the signed-in user's id for assigned to me, never the word me", () => {
    expect(alertQuery(new URLSearchParams("assignee=me"), 7).get("assignee")).toBe("7");
    expect(alertQuery(new URLSearchParams("assignee=me")).has("assignee")).toBe(false);
  });
});

const offline = (changes: Partial<ConnectivityAlert> = {}) =>
  ({
    uuid: "c1",
    kind: "device_offline",
    workflow_uuid: null,
    workflow_name: null,
    device_uuid: "d1",
    device_name: "Hot work box 2",
    subject: { type: "device", uuid: "d1", name: "Hot work box 2" },
    devices: [{ uuid: "d1", name: "Hot work box 2" }],
    condition: "active",
    cause: "missed_check_in",
    stopped_reason: null,
    threshold_seconds: 1020,
    threshold_automatic: true,
    reporting_interval_seconds: 240,
    poll_interval_seconds: 300,
    ...changes,
  }) as ConnectivityAlert;

describe("Device offline alerts (spec 018)", () => {
  it("names a connectivity alert by its kind and subject", () => {
    expect(alertTitle(offline())).toBe("Device offline — Hot work box 2");
    expect(
      alertTitle(offline({ kind: "gateway_offline", subject: { type: "gateway", uuid: "g1", name: "Yard gateway" } })),
    ).toBe("Gateway offline — Yard gateway");
  });
  it("reads the cause, and a stopped alert as stopped rather than cleared", () => {
    expect(alertCause(offline())).toBe("Missed check-in");
    expect(alertCondition(offline())).toBe("active");
    const stopped = offline({ condition: "cleared", stopped_reason: "device_deactivated", cause: "death_certificate" });
    expect(alertCondition(stopped)).toBe("stopped");
    expect(alertCause(stopped)).toBe("Death certificate · stopped: device deactivated");
    expect(alertCondition(offline({ condition: "cleared" }))).toBe("cleared");
  });
  it("says in words what a connectivity alert found", () => {
    const at = () => "13:59";
    expect(offlineText(offline({ last_seen_at: "2026-10-18T13:59:00Z", devices_total: 1 }), at)).toBe("Nothing heard since 13:59.");
    expect(offlineText(offline({ last_seen_at: null }), at)).toBe("It was never heard from.");
    expect(offlineText(offline({ kind: "gateway_offline", last_seen_at: "2026-10-18T13:59:00Z", devices_total: 14 }), at)).toBe("Nothing heard since 13:59. 14 devices went quiet with it.");
    expect(offlineText(offline({ kind: "gateway_offline", last_seen_at: "2026-10-18T13:59:00Z", devices_total: 1 }), at)).toContain("1 device went quiet with it.");
    expect(offlineText(offline({ kind: "override_unreleased" }), at)).toContain("Still out of automatic");
  });

  it("explains an automatic threshold from the reporting and poll intervals", () => {
    expect(thresholdText(offline())).toBe("17 min, automatic");
    expect(thresholdSource(offline())).toBe("Automatic: 3 × 4 min reporting interval + 5 min poll, at least 15 min");
    expect(thresholdText(offline({ threshold_seconds: null }))).toBeNull();
    expect(thresholdText(offline({ threshold_seconds: 3600, threshold_automatic: false }))).toBe("1 h, set");
  });
  it("groups connectivity sources by kind and subject, workflows by workflow and device", () => {
    expect(sourceKey(offline())).toBe("device_offline|device:d1");
    const workflow = { kind: "workflow", workflow_uuid: "w1", device_uuid: "d1" } as Alert;
    expect(sourceKey(workflow)).toBe("w1|d1");
    expect(sourceKey({ latest: offline() } as never)).toBe("device_offline|device:d1");
  });
  it("finds a gateway alert's occurrences through a device it lists, matched by subject", () => {
    const gateway = offline({
      kind: "gateway_offline",
      device_uuid: null,
      subject: { type: "gateway", uuid: "g1", name: "Yard gateway" },
      devices: [{ uuid: "d7", name: "Meter" }],
    });
    expect(subjectQuery(gateway).toString()).toBe("kind%5B%5D=gateway_offline&device=d7");
    expect(sameSubject(gateway, { ...gateway, uuid: "c2" })).toBe(true);
    expect(sameSubject(gateway, { ...gateway, subject: { type: "gateway", uuid: "g2", name: "Other" } })).toBe(false);
    expect(sameSubject(gateway, offline())).toBe(false);
  });
  it("sends the kind filter as a repeated kind[] and ignores unknown kinds", () => {
    const page = new URLSearchParams("kind=device_offline&kind=gateway_offline&kind=nonsense");
    expect(kindsOf(page)).toEqual(["device_offline", "gateway_offline"]);
    expect(alertQuery(page).getAll("kind[]")).toEqual(["device_offline", "gateway_offline"]);
    expect(alertQuery(page).has("kind")).toBe(false);
  });
});

describe("Event log vocabulary", () => {
  it("uses Active and Cleared for firing, recovered and clear events", () => {
    expect(eventState({ status: "firing", active: true })).toBe("Active");
    expect(eventState({ status: "firing", active: false })).toBe("Cleared");
    expect(eventState({ status: "resolved", active: false })).toBe("Cleared");
  });
  it("names device offline events, and any type it does not know, without failing", () => {
    expect(eventSourceLabel("connectivity")).toBe("Device offline");
    expect(eventSourceLabel("workflow")).toBe("Workflow alerts");
    expect(eventSourceLabel("billing_limit")).toBe("Billing limit");
    expect(Object.keys(eventSources)).toEqual(["workflow", "connectivity", "service", "watchdog"]);
  });
  it("redirects notification center links into the event log and Settings", () => {
    expect(
      legacyNotificationPath("org-1", new URLSearchParams("status=resolved&source=service")),
    ).toBe("/organizations/org-1/alerts/events?status=cleared&source=service");
    expect(legacyNotificationPath("org-1", new URLSearchParams("tab=preferences&page=3"))).toBe(
      "/organizations/org-1/settings/my-notifications",
    );
  });
});

describe("What raised an automation alert", () => {
  const reading = { device_uuid: "d", parameter_uuid: "p", name: "Flow rate", unit: "L/min" };
  const trigger = (values: Partial<AlertTrigger>): AlertTrigger => ({
    readings: [reading],
    condition: null,
    sustained_seconds: null,
    window: null,
    ...values,
  });

  it("says which reading crossed which limit, and how long it had to hold", () => {
    const above = { kind: "compare", operator: "gt", value: 10 } as const;
    expect(triggerSentence(trigger({ condition: above }))).toBe("Flow rate went above 10 L/min.");
    expect(triggerSentence(trigger({ condition: above, sustained_seconds: 300 }))).toBe(
      "Flow rate stayed above 10 L/min for 5 min.",
    );
    expect(
      triggerSentence(trigger({ condition: { kind: "compare", operator: "lt", value: 1 } })),
    ).toBe("Flow rate went below 1 L/min.");
    expect(
      triggerSentence(
        trigger({ condition: { kind: "hysteresis", activate_above: 30, clear_below: 25 } }),
      ),
    ).toBe("Flow rate went above 30 L/min. It clears below 25 L/min.");
    expect(triggerLimit(trigger({ condition: above }))).toBe(10);
    expect(
      triggerLimit(trigger({ condition: { kind: "hysteresis", activate_above: 30, clear_below: 25 } })),
    ).toBe(30);
  });

  it("names the readings without a limit when more than one comparison decides it", () => {
    expect(
      triggerSentence(
        trigger({ readings: [reading, { ...reading, parameter_uuid: "q", name: "Pressure", unit: "bar" }] }),
      ),
    ).toBe("This automation watches Flow rate and Pressure.");
    expect(triggerLimit(trigger({}))).toBeNull();
  });

  it("says nothing when there is no reading to name", () => {
    expect(triggerSentence(null)).toBeNull();
    expect(triggerSentence(undefined)).toBeNull();
    expect(triggerSentence(trigger({ readings: [] }))).toBeNull();
    expect(triggerSentence(trigger({ readings: [{ ...reading, name: null }] }))).toBeNull();
    // An unnamed reading still has a limit worth stating.
    expect(
      triggerSentence(
        trigger({
          readings: [{ ...reading, name: null }],
          condition: { kind: "compare", operator: "gte", value: 5 },
        }),
      ),
    ).toBe("The reading reached 5 L/min.");
  });

  it("puts the time beside the condition mark", () => {
    const at = "2026-11-16T20:00:00Z";
    expect(alertSpan({ activated_at: at, cleared_at: null }, Date.parse(at) + 5 * 86_400_000)).toBe("for 5 d");
    expect(alertSpan({ activated_at: at, cleared_at: "2026-11-16T20:04:00Z" })).toBe("after 4 min");
    expect(alertSpan({ activated_at: null, cleared_at: null })).toBe("");
  });
});

describe("Alerts on a phone (spec 056)", () => {
  const at = (query: string) => viewOf(new URLSearchParams(query));

  it("lets the address choose the view, and chooses itself only without one", () => {
    expect(at("")).toBeNull();
    expect(at("sort=activated")).toBeNull();
    expect(at("for=me")).toBe("mine");
    expect(at("condition=cleared")).toBe("cleared");
    expect(at("condition=all")).toBe("all");
    expect(at("condition=active")).toBe("active");
    // A filter without a view means all active, as it does on a computer.
    expect(at("acknowledged=0")).toBe("active");
    expect(at("search=cold")).toBe("active");
    expect(at("for=me&search=cold")).toBe("mine");
  });

  it("names one view in the address and keeps the filters", () => {
    expect(withView(new URLSearchParams("condition=cleared&kind=workflow"), "mine").toString()).toBe("kind=workflow&for=me");
    expect(withView(new URLSearchParams("for=me&kind=workflow"), "cleared").toString()).toBe("kind=workflow&condition=cleared");
  });

  it("offers acknowledging only to who may, and only once", () => {
    expect(mayAcknowledge({ acknowledged_at: null }, { manage: true })).toBe(true);
    expect(mayAcknowledge({ acknowledged_at: null }, { manage: false })).toBe(false);
    expect(mayAcknowledge({ acknowledged_at: "2026-10-09T10:00:00Z" }, { manage: true })).toBe(false);
  });

  it("lets the alert say who may, once the API answers it (spec 053)", () => {
    expect(mayAcknowledge({ acknowledged_at: null, may_acknowledge: true }, { manage: false })).toBe(true);
    expect(mayAcknowledge({ acknowledged_at: null, may_acknowledge: false }, { manage: false })).toBe(false);
    expect(mayAcknowledge({ acknowledged_at: "2026-10-09T10:00:00Z", may_acknowledge: true }, { manage: false })).toBe(false);
  });

  it("offers a source of several only to managers, and to a viewer among their own", () => {
    const row = (told: boolean, occurrences: number | null) =>
      ({
        key: "a",
        alert: { acknowledged_at: null, may_acknowledge: told },
        source: occurrences && { occurrences, unacknowledged: occurrences },
      }) as never;
    const viewer = { manage: false };
    expect([row(true, null), row(true, 1), row(true, 3), row(false, 1)].map((item) => mayAcknowledgeRow(item, viewer))).toEqual([true, true, false, false]);
    expect([row(true, 3), row(false, 3)].map((item) => mayAcknowledgeRow(item, viewer, true))).toEqual([true, false]);
    expect(mayAcknowledgeRow(row(true, 3), { manage: true })).toBe(true);
  });

  it("counts what a row still has to have acknowledged", () => {
    const alert = { acknowledged_at: null } as Alert;
    expect(waiting({ key: "a", alert, source: null })).toBe(1);
    expect(waiting({ key: "a", alert: { ...alert, acknowledged_at: "2026-10-09T10:00:00Z" }, source: null })).toBe(0);
    expect(waiting({ key: "a", alert, source: { unacknowledged: 4 } as never })).toBe(4);
  });

  it("says a value as its profile shows it, and nothing for a value nobody can trust", () => {
    const reading = { value: 8.44, quality: "good", uncertain: false, source_bad: false, observed_at: null, received_at: null } as const;
    const shown = { unit: "°C", precision: 1 };
    expect(readingText(reading, shown)).toBe("8.4 °C");
    expect(readingText({ ...reading, value: true }, shown)).toBe("On");
    expect(readingText({ ...reading, source_bad: true }, shown)).toBeNull();
    expect(readingText({ ...reading, quality: "invalid" }, shown)).toBeNull();
    expect(readingText(null, shown)).toBeNull();
  });

  it("never rounds a limit to another one", () => {
    const limit = (value: number) => ({ limit: { kind: "compare", operator: "gt", value } as const, unit: "°C", precision: 1 });
    expect(limitText(limit(5))).toBe("limit 5.0 °C");
    expect(limitText(limit(5.25))).toBe("limit 5.25 °C");
    expect(limitText({ limit: null, unit: null, precision: null })).toBeNull();
  });

  it("puts rows under the day they happened, in their order", () => {
    const now = new Date(2026, 9, 9, 12).getTime();
    const rows = [new Date(2026, 9, 9, 11), new Date(2026, 9, 9, 1), new Date(2026, 9, 8, 23), new Date(2026, 9, 2, 8)].map((date) => date.toISOString());
    const days = byDay(rows, (row) => row, now);
    expect(days.map((day) => day.rows.length)).toEqual([2, 1, 1]);
    expect(days.slice(0, 2).map((day) => day.title)).toEqual(["Today", "Yesterday"]);
  });
});
