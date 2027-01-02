import { describe, expect, it, vi } from "vitest";
import type {
  DashboardSource,
  DeviceDetail,
  Measurement,
} from "@iot-os/api-client";
import fixture from "../../../../contracts/dashboards/v1/panel-suggestions.fixture.json";
import {
  absoluteError,
  appendLayout,
  appliedParameters,
  bandColor,
  bandFor,
  cleanLayouts,
  compactLayouts,
  dateInput,
  DEFAULT_VIEW,
  gaugeSegments,
  historyRefresh,
  inputDate,
  NEUTRAL,
  newWidget,
  profilePrecision,
  seriesColor,
  seriesStats,
  tickFormatter,
  toCsv,
  readView,
  resolveRange,
  gridColumns,
  phoneColumns,
  responsiveLayouts,
  rowHeight,
  rowsFor,
  thresholdError,
  valueBands,
  widgetError,
  writeView,
} from "./model";
import { TONE_COLOR } from "./profileDisplay";
import { createRequestQueue } from "./requests";

const source: DashboardSource = {
  device_uuid: "device",
  parameter_uuid: "parameter",
  label: "Temperature",
  unit: "C",
  data_type: "number",
  precision: null,
  color: "#2563eb",
  base: { label: "Below range", color: "#64748b" },
  thresholds: [-10, 0, 20, 40, 80].map((value) => ({
    value,
    label: String(value),
    color: "#2563eb",
  })),
};
const reading = (value: number, quality: Measurement["quality"] = "good") =>
  ({ value, quality }) as Measurement;
describe("per-parameter thresholds", () => {
  it("supports more than three bands, negatives, and inclusive lower boundaries", () => {
    expect(bandFor(source, reading(-11)).label).toBe("Below range");
    expect(bandFor(source, reading(-10)).label).toBe("-10");
    expect(bandFor(source, reading(19.99)).label).toBe("0");
    expect(bandFor(source, reading(20)).label).toBe("20");
    expect(bandFor(source, reading(900)).label).toBe("80");
  });
  it("prioritizes measurement quality and handles no reading", () => {
    for (const state of ["stale", "invalid", "inactive"] as const)
      expect(bandFor(source, reading(20, state)).label).toBe(state);
    expect(bandFor(source).label).toBe("No reading");
  });
  it("rejects duplicate and non-finite boundaries", () => {
    expect(
      thresholdError({
        ...source,
        thresholds: [source.thresholds[0], source.thresholds[0]],
      }),
    ).toMatch(/same value/);
    expect(
      thresholdError({
        ...source,
        thresholds: [{ ...source.thresholds[0], value: NaN }],
      }),
    ).toMatch(/Enter a value/);
    expect(thresholdError(source)).toBeNull();
  });
  it("creates panels without domain-specific rules and validates chart units", () => {
    const panel = newWidget("timeseries");
    expect(panel.config.sources).toEqual([]);
    panel.config.sources = [
      source,
      { ...source, parameter_uuid: "another", unit: "V" },
    ];
    expect(widgetError(panel)).toMatch(/same unit/);
    panel.config.sources[1].unit = "C";
    expect(widgetError(panel)).toBeNull();
  });
  it("takes up to 30 counters of one unit in a consumption panel", () => {
    const panel = newWidget("consumption");
    const meters = (count: number) => Array.from({ length: count }, (_, n) => ({ ...source, device_uuid: `d${n}`, unit: "kWh" }));
    panel.config.sources = meters(30);
    expect(widgetError(panel)).toBeNull();
    panel.config.sources = meters(31);
    expect(widgetError(panel)).toBe("A consumption panel shows up to 30 counters.");
  });
  it("defaults new control panels to a responsive card grid", () => {
    expect(newWidget("controls").config.columns).toBe("auto");
    expect(newWidget("status").config.columns).toBeUndefined();
  });
});
describe("band colours", () => {
  it("draws the server's tone bands in the skin's tone colours", () => {
    // The server saves these hex values for named tones (PanelSuggestions::TONES).
    for (const [tone, hex] of Object.entries(fixture.tones))
      expect(bandColor(hex)).toBe(TONE_COLOR[tone as keyof typeof TONE_COLOR]);
    expect(bandColor(NEUTRAL.color)).toBe("var(--muted-foreground)");
    expect(bandColor("#123456")).toBe("#123456");
  });
});

describe("historical viewing state", () => {
  it("rolls relative ranges but never moves absolute ranges", () => {
    const at = Date.parse("2026-09-09T12:00:00Z");
    const window = resolveRange(DEFAULT_VIEW.range, at);
    expect(window).toEqual({
      from: "2026-09-09T06:00:00.000Z",
      to: "2026-09-09T12:00:00.000Z",
    });
    expect(resolveRange({ mode: "absolute", ...window }, at + 10000)).toEqual(
      window,
    );
  });
  it("round trips independent URL overrides without mutating saved defaults", () => {
    const before = structuredClone(DEFAULT_VIEW);
    const value = {
      ...DEFAULT_VIEW,
      timezone: "utc" as const,
      refresh: 0 as const,
      range: {
        mode: "absolute" as const,
        from: "2026-01-01T00:00:00.000Z",
        to: "2026-01-02T00:00:00.000Z",
      },
    };
    const params = writeView(new URLSearchParams("keep=yes&range=6h"), value);
    expect(readView(params, DEFAULT_VIEW)).toEqual(value);
    expect(params.get("keep")).toBe("yes");
    expect(params.has("range")).toBe(false);
    expect(DEFAULT_VIEW).toEqual(before);
    expect(readView(new URLSearchParams(), DEFAULT_VIEW)).toEqual(before);
  });
  it("validates ordering, future times, and maximum intervals", () => {
    expect(absoluteError("bad", "bad")).toMatch(/valid/);
    expect(absoluteError("2026-01-02", "2026-01-01")).toMatch(/after/);
    expect(absoluteError("2026-01-01", "2099-01-01")).toMatch(/future/);
    expect(absoluteError("2025-01-01", "2026-01-01")).toBeNull();
    expect(absoluteError("2024-06-01", "2026-01-01")).toMatch(/400 days/);
  });
  it("converts UTC and local inputs using the date-specific offset", () => {
    const iso = "2026-01-15T12:30:45.000Z";
    expect(inputDate(dateInput(iso, "utc"), "utc")).toBe(iso);
    expect(inputDate(dateInput(iso, "browser"), "browser")).toBe(iso);
    expect(inputDate("not a date", "browser")).toBe("");
  });
});
describe("configuration and layout", () => {
  it("scales missing breakpoints without changing saved layouts", () => {
    const layout = {
      lg: [
        { i: "one", x: 0, y: 0, w: 6, h: 6 },
        { i: "two", x: 6, y: 0, w: 6, h: 6 },
      ],
    };
    const result = responsiveLayouts(layout);
    expect(result.md?.map((i) => [i.x, i.w, i.y])).toEqual([
      [0, 5, 0],
      [5, 5, 0],
    ]);
    expect(result.xs?.map((i) => [i.x, i.w, i.y])).toEqual([
      [0, 1, 0],
      [0, 1, 6],
    ]);
    expect(result.lg).toEqual(layout.lg);
    expect(Object.keys(layout)).toEqual(["lg"]);
  });
  it("reads one column where half a phone is too narrow, in the computer layout's order, each panel tall enough", () => {
    const layout = {
      lg: [
        { i: "table", x: 0, y: 4, w: 4, h: 8 },
        { i: "chart", x: 4, y: 0, w: 8, h: 8 },
        { i: "stat", x: 0, y: 0, w: 4, h: 4 },
        { i: "text", x: 4, y: 8, w: 8, h: 4 },
      ],
      // A one-column layout saved from a narrow computer window.
      xs: [
        { i: "text", x: 0, y: 0, w: 1, h: 4 },
        { i: "stat", x: 0, y: 4, w: 1, h: 4 },
        { i: "chart", x: 0, y: 8, w: 1, h: 8 },
        { i: "table", x: 0, y: 16, w: 1, h: 8 },
      ],
    };
    const widgets = [
      { id: "stat", type: "status" as const },
      { id: "chart", type: "timeseries" as const },
      { id: "table", type: "table" as const },
      { id: "text", type: "text" as const },
    ];
    const phone = responsiveLayouts(layout, { widgets, columns: 1 });
    for (const key of ["xs", "xxs"])
      expect(phone[key]?.map((item) => [item.i, item.x, item.y, item.w, item.h])).toEqual([
        ["stat", 0, 0, 1, 6],
        ["chart", 0, 6, 1, 12],
        ["table", 0, 18, 1, 16],
        ["text", 0, 34, 1, 4],
      ]);
    // The computer layouts are untouched, and wider screens keep the saved one column.
    expect(phone.lg).toEqual(responsiveLayouts(layout).lg);
    expect(phone.md).toEqual(responsiveLayouts(layout).md);
    expect(responsiveLayouts(layout).xs).toEqual(layout.xs);
    expect(responsiveLayouts(layout).xxs?.map((item) => item.h)).toEqual([4, 8, 8, 4]);
  });
  it("puts gauges and single figures two to a row on phones, in reading order, and an odd one over both", () => {
    const at = (i: string, x: number, y: number, w = 3, h = 5) => ({ i, x, y, w, h })
    const layout = {
      lg: [at("b", 3, 0, 3, 8), at("a", 0, 0), at("c", 6, 0), at("chart", 0, 8, 12, 12), at("d", 0, 20), at("e", 3, 20), at("rows", 6, 20), at("f", 9, 20), at("two", 0, 25), at("g", 3, 25)],
      // Saved from a narrow computer window: a phone does not follow it.
      xs: [at("g", 0, 0, 1)],
    }
    const one = (id: string, type: "gauge" | "status" = "gauge", config: object = {}) => ({ id, type, config: { sources: [{}], ...config } as never })
    const widgets = [
      one("a"), one("b", "status"), one("c"), { id: "chart", type: "timeseries" as const }, one("d"), one("e", "status"),
      one("rows", "status", { layout: "rows" }), one("f"), one("two", "gauge", { sources: [{}, {}] }), one("g"),
    ]
    const phone = responsiveLayouts(layout, { widgets, columns: 2 })
    for (const key of ["xs", "xxs"])
      expect(phone[key]?.map((item) => [item.i, item.x, item.y, item.w, item.h])).toEqual([
        ["a", 0, 0, 1, 8],
        ["b", 1, 0, 1, 8],
        ["c", 0, 8, 2, 6],
        ["chart", 0, 14, 2, 12],
        ["d", 0, 26, 1, 6],
        ["e", 1, 26, 1, 6],
        ["rows", 0, 32, 2, 6],
        ["f", 0, 38, 2, 6],
        ["two", 0, 44, 2, 6],
        ["g", 0, 50, 2, 6],
      ])
    expect(phone.lg).toEqual(responsiveLayouts(layout).lg)
    expect(layout.xs).toHaveLength(1)
  })
  it("has two columns on a phone only while each half can be read", () => {
    // 320, 360 and 390 px less the page's margins; then 390 px with text at 200%.
    expect([288, 328, 358].map((width) => phoneColumns(width, 4, 16))).toEqual([2, 2, 2])
    expect(phoneColumns(326, 4, 32)).toBe(1)
    const layout = { lg: [{ i: "a", x: 0, y: 0, w: 3, h: 4 }] }
    const tall = (text: number) => responsiveLayouts(layout, { widgets: [{ id: "a", type: "gauge" }], columns: 1, text }).xxs![0].h
    expect([0.9, 1, 1.25, 2].map(tall)).toEqual([6, 6, 8, 12])
    expect(gridColumns(2)).toMatchObject({ lg: 12, xs: 2, xxs: 2 })
    expect(gridColumns(null)).toMatchObject({ lg: 12, xs: 1, xxs: 1 })
  })
  it("spans one original 48 px row with two rows and their gap, in every skin", () => {
    for (const gap of [0, 12]) {
      expect(2 * rowHeight(gap) + gap).toBe(48)
      // A saved height of h old rows takes 2h new rows and the same pixels.
      expect(10 * rowHeight(gap) + 9 * gap).toBe(5 * 48 + 4 * gap)
      expect(rowsFor(48, gap)).toBe(2)
      expect(rowsFor(49, gap)).toBe(3)
    }
    expect(rowsFor(100000, 12)).toBe(200)
  })
  it("keeps a panel taller than its phone minimum at its own height", () => {
    const layout = { lg: [{ i: "chart", x: 0, y: 0, w: 12, h: 18 }] };
    const phone = responsiveLayouts(layout, { widgets: [{ id: "chart", type: "timeseries" }], columns: 2 });
    expect(phone.xxs?.[0].h).toBe(18);
  });
  it("offers last-applied parameters without latest telemetry", () => {
    const device = {
      applied_configuration_uuid: null,
      last_applied_configuration_uuid: "previous",
      configurations: [
        {
          uuid: "previous",
          definition: {
            profile_canonical_json: JSON.stringify({
              parameters: [{ uuid: "p", label: "Awaiting measurement" }],
            }),
          },
        },
      ],
    } as unknown as DeviceDetail;
    expect(appliedParameters(device)[0].label).toBe("Awaiting measurement");
  });
  it("preserves layout IDs and appends independently at each breakpoint", () => {
    const original = {
      lg: [{ i: "one", x: 0, y: 0, w: 6, h: 10 }],
      xs: [{ i: "one", x: 0, y: 0, w: 1, h: 10 }],
    };
    const next = appendLayout(original, { id: "two" });
    expect(next.lg?.[1]).toEqual({ i: "two", x: 6, y: 0, w: 6, h: 12 });
    expect(next.xs?.[1].w).toBe(1);
    expect(original.lg).toHaveLength(1);
    expect(cleanLayouts(next)).toEqual(next);
  });
  it("adds below all panels at every breakpoint even when earlier gaps exist", () => {
    const layouts = {
      lg: [{ i: "one", x: 0, y: 40, w: 6, h: 12 }],
      xs: [{ i: "one", x: 0, y: 80, w: 1, h: 16 }],
    };
    const result = appendLayout(layouts, { id: "two" }, "bottom");
    expect(result.lg?.[1]).toEqual({ i: "two", x: 0, y: 52, w: 6, h: 12 });
    expect(result.xs?.[1]).toEqual({ i: "two", x: 0, y: 96, w: 1, h: 12 });
    expect(layouts.lg).toHaveLength(1);
  });
  it("adds below the lowest panel, in its columns, so compaction keeps it at the bottom", () => {
    const result = appendLayout(
      {
        lg: [
          { i: "short", x: 0, y: 0, w: 6, h: 12 },
          { i: "tall", x: 6, y: 0, w: 6, h: 60 },
        ],
      },
      { id: "two" },
      "bottom",
    );
    expect(result.lg?.[2]).toEqual({ i: "two", x: 6, y: 60, w: 6, h: 12 });
    expect(compactLayouts(result).lg?.[2]).toEqual({ i: "two", x: 6, y: 60, w: 6, h: 12 });
  });
});
it("bounds concurrent requests and removes aborted queued work", async () => {
  const run = createRequestQueue(1),
    controller = new AbortController();
  let release!: () => void;
  const first = run(
    new AbortController().signal,
    () =>
      new Promise<void>((resolve) => {
        release = resolve;
      }),
  );
  await Promise.resolve();
  const request = vi.fn(async () => 1);
  const second = run(controller.signal, request);
  const rejected = expect(second).rejects.toMatchObject({ name: "AbortError" });
  controller.abort();
  await rejected;
  release();
  await first;
  expect(request).not.toHaveBeenCalled();
  await expect(run(new AbortController().signal, async () => 2)).resolves.toBe(
    2,
  );
});

import {
  locationPresentation,
  type LocationOverviewData,
} from "@iot-os/ui/components/workflow-overview";
const overview: LocationOverviewData = {
  workflow_name: "Boundary",
  deployment_status: "active",
  snapshot: {
    evaluated_at: "2026-09-25T00:00:00Z",
    max_age_seconds: 60,
    geometry: { coordinates: [] },
    fix: {
      event_id: "one",
      status: "valid",
      reason: "eligible",
      observed_at: "2026-09-25T00:00:00Z",
      received_at: "2026-09-25T00:00:00Z",
      historical: false,
      point: { latitude: 51, longitude: -114, accuracy_metres: null },
    },
    execution: {
      enabled: true,
      stopped_reason: null,
      consumer_healthy: true,
      state: {
        last_event_id: "one",
        condition: "inside",
        active: false,
        expires_at: "2026-09-25T00:01:00Z",
      },
    },
  },
};
it("expires location while refresh is paused and preserves unknown accuracy", () => {
  const now = Date.parse("2026-09-25T00:00:30Z");
  expect(locationPresentation(overview, now).point?.accuracy_metres).toBeNull();
  expect(locationPresentation(overview, now).condition).toBe("inside");
  expect(locationPresentation(overview, now + 60000).point).toBeNull();
  expect(locationPresentation(overview, now + 60000).condition).toBe("unknown");
  const incomplete = structuredClone(overview);
  incomplete.snapshot!.fix = {
    ...incomplete.snapshot!.fix!,
    status: "unknown",
    reason: "incomplete_fix",
    point: null,
  };
  expect(locationPresentation(incomplete, now).condition).toBe("unknown");
  const lagged = structuredClone(overview);
  lagged.snapshot!.execution.state.last_event_id = "earlier";
  expect(locationPresentation(lagged, now).condition).toBe("unknown");
  const historical = structuredClone(overview);
  historical.snapshot!.fix!.historical = true;
  expect(locationPresentation(historical, now + 60000).label).toBe(
    "Historical location",
  );
  expect(locationPresentation(historical, now).condition).toBe("unknown");
  const stopped = structuredClone(overview);
  stopped.snapshot!.execution.enabled = false;
  expect(locationPresentation(stopped, now).point).toBeNull();
});
it("requires GPS devices for maps and a workflow for alert panels", () => {
  const location = newWidget("location");
  expect(widgetError(location)).toBe("Choose at least one GPS device.");
  location.config.location_device_uuids = ["device"];
  expect(widgetError(location)).toBeNull();
  const alerts = newWidget("alerts");
  expect(widgetError(alerts)).toBe("Choose a workflow.");
  alerts.config.workflow_uuid = "workflow";
  expect(widgetError(alerts)).toBeNull();
});

describe("new panel types", () => {
  it("validates gauge scale, text and device health settings", () => {
    const gauge = newWidget("gauge");
    gauge.config.sources = [source];
    expect(widgetError(gauge)).toBeNull();
    gauge.config.max = 0;
    expect(widgetError(gauge)).toMatch(/maximum/);
    gauge.config.max = 100;
    gauge.config.sources = [1, 2, 3, 4, 5].map((n) => ({ ...source, parameter_uuid: String(n) }));
    expect(widgetError(gauge)).toMatch(/up to 4/);
    const text = newWidget("text");
    expect(widgetError(text)).toMatch(/text/);
    text.config.text = "<b>Call the site</b>";
    expect(widgetError(text)).toBeNull();
    const health = newWidget("device_health");
    expect(widgetError(health)).toMatch(/device/);
    health.config.devices = [{ device_uuid: "device" }];
    expect(widgetError(health)).toBeNull();
  });
  it("splits a gauge scale into band segments clipped to min and max", () => {
    const segments = gaugeSegments(
      { ...source, thresholds: [{ value: 225, label: "Normal", color: "#00ff00" }, { value: 300, label: "High", color: "#ff0000" }] },
      220,
      240,
    );
    expect(segments.map((s) => [s.label, s.from, s.to])).toEqual([
      ["Below range", 0, 25],
      ["Normal", 25, 100],
    ]);
  });
  it("uses the profile precision when the panel sets none", () => {
    const device = {
      applied_configuration_uuid: "c",
      configurations: [
        {
          uuid: "c",
          definition: {
            profile_canonical_json: JSON.stringify({
              parameters: [{ uuid: "parameter", display: { precision: 2 } }],
            }),
          },
        },
      ],
    } as unknown as DeviceDetail;
    expect(profilePrecision(device, "parameter")).toBe(2);
    expect(profilePrecision(device, "other")).toBeUndefined();
  });
});
describe("chart helpers", () => {
  it("maps default colours to skin variables and keeps custom ones", () => {
    expect(seriesColor("#3987E5")).toBe("var(--widget-series-1)");
    expect(seriesColor("#16a34a")).toBe("var(--widget-series-2)");
    expect(seriesColor("#123456")).toBe("#123456");
  });
  it("sizes axis ticks to the range", () => {
    const at = Date.parse("2026-09-09T12:30:00Z");
    expect(tickFormatter(3600000, "utc")(at)).toMatch(/12:30/);
    expect(tickFormatter(30 * 86400000, "utc")(at)).not.toMatch(/12:30/);
    // Within a week, midnight names the day and other ticks keep the time.
    const midnight = Date.UTC(2026, 9, 5);
    expect(tickFormatter(7 * 86400000, "utc")(midnight)).toMatch(/5/);
    expect(tickFormatter(7 * 86400000, "utc")(midnight)).not.toMatch(/00:00/);
    expect(tickFormatter(7 * 86400000, "utc")(midnight + 12 * 3600000)).toMatch(/12:00/);
  });
  it("summarizes known values and escapes CSV cells", () => {
    expect(seriesStats([null, 2, 4, null])).toEqual({ min: 2, avg: 3, max: 4, last: 4 });
    expect(seriesStats([null])).toBeNull();
    expect(toCsv([["a", 'say "hi", ok'], [null, { v: 1 }]])).toBe(
      'a,"say ""hi"", ok"\r\n,"{""v"":1}"\r\n',
    );
    expect(toCsv([["=cmd()", -2.5]])).toBe("'=cmd(),-2.5\r\n");
  });
});

describe("valueBands", () => {
  it("turns the base band and thresholds into value ranges and skips neutral bands", () => {
    const source = {
      base: { label: "Current", color: "#64748b" },
      thresholds: [
        { value: 30, label: "critical", color: "#dc2626" },
        { value: 25, label: "warning", color: "#d97706" },
      ],
    } as Parameters<typeof valueBands>[0]
    expect(valueBands(source)).toEqual([
      { from: 25, to: 30, color: "#d97706", label: "warning" },
      { from: 30, to: null, color: "#dc2626", label: "critical" },
    ])
    expect(valueBands({ ...source, base: { label: "Low", color: "#dc2626" } })[0]).toEqual({
      from: null,
      to: 25,
      color: "#dc2626",
      label: "Low",
    })
  })
})

describe("compactLayouts", () => {
  it("floats panels up to the panel above or the top, as the grid draws them", () => {
    const layouts = compactLayouts({
      lg: [
        { i: "status", x: 0, y: 0, w: 6, h: 6 },
        // Dragged down by accident: nothing above it, so it returns to the top.
        { i: "chart", x: 6, y: 24, w: 6, h: 6 },
        // Under the status panel with a gap: it sticks to the panel above.
        { i: "table", x: 0, y: 15, w: 6, h: 4 },
      ],
      xs: [{ i: "status", x: 0, y: 3, w: 1, h: 6 }],
    });
    expect(layouts.lg).toEqual([
      { i: "status", x: 0, y: 0, w: 6, h: 6 },
      { i: "chart", x: 6, y: 0, w: 6, h: 6 },
      { i: "table", x: 0, y: 6, w: 6, h: 4 },
    ]);
    expect(layouts.xs).toEqual([{ i: "status", x: 0, y: 0, w: 1, h: 6 }]);
  });
  it("pushes an overlapped panel below the one that grew", () => {
    const layouts = compactLayouts({
      lg: [
        { i: "grown", x: 0, y: 0, w: 6, h: 10 },
        { i: "below", x: 0, y: 6, w: 6, h: 4 },
      ],
    });
    expect(layouts.lg?.find((item) => item.i === "below")?.y).toBe(10);
  });
});

describe("historyRefresh", () => {
  it("keeps short relative ranges on the dashboard refresh and paces long ones by their span", () => {
    const view = (preset: "6h" | "30d", refresh: 0 | 5) => ({ ...DEFAULT_VIEW, range: { mode: "relative" as const, preset }, refresh });
    expect(historyRefresh(view("6h", 5))).toBe(5400);
    expect(historyRefresh(view("30d", 5))).toBe(648000);
    expect(historyRefresh(view("30d", 0))).toBe(false);
    expect(historyRefresh({ ...DEFAULT_VIEW, range: { mode: "absolute", from: "2026-10-01T00:00:00Z", to: "2026-10-02T00:00:00Z" }, refresh: 5 })).toBe(false);
  });
});
