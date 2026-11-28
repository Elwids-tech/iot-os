import type { PointMap } from "@iot-os/api-client";
import { DataTable, type DataColumn } from "@iot-os/ui/components/data-table";

type Equipment = PointMap["equipment"][number];
type Reading = PointMap["readings"][number];

/** The points a map reads: every reading on every equipment, as the limit counts them. */
export const pointsOf = (map: PointMap) => map.readings.length * map.equipment.length;

/** "14 devices, 4 readings, 56 points". */
export function pointMapSummary(map: PointMap) {
  const devices = map.equipment.length;
  const readings = map.readings.length;
  return `${devices} ${devices === 1 ? "device" : "devices"}, ${readings} ${readings === 1 ? "reading" : "readings"}, ${pointsOf(map).toLocaleString()} points`;
}

/** A point map the assistant proposes, as equipment and readings, with what changes from the current one (spec 038 T083). */
export function PointMapProposal({ map, current }: { map: PointMap; current?: PointMap | null }) {
  const before = new Set((current?.equipment ?? []).map((e) => e.source_id));
  const beforeReadings = new Set((current?.readings ?? []).map((r) => r.key));
  const added = current ? map.equipment.filter((e) => !before.has(e.source_id)).length : null;
  const removed = current ? (current.equipment ?? []).filter((e) => !map.equipment.some((m) => m.source_id === e.source_id)).length : null;
  const equipmentColumns: DataColumn<Equipment>[] = [
    {
      id: "name",
      header: "Equipment",
      cell: (e) => (
        <span className="flex flex-col">
          <span className="font-medium">{e.display_name || e.source_id.split("/").pop()}</span>
          <span className="text-meta text-muted-foreground">{e.source_id.split("/").slice(0, -1).join(" / ")}</span>
        </span>
      ),
      value: (e) => e.display_name || e.source_id,
      sortable: true,
      searchable: true,
      mobile: "title",
    },
    ...(current
      ? [{ id: "change", header: "Change", cell: (e: Equipment) => (before.has(e.source_id) ? "Kept" : "Added"), value: (e: Equipment) => (before.has(e.source_id) ? "kept" : "added") }]
      : []),
  ];
  const readingColumns: DataColumn<Reading>[] = [
    { id: "name", header: "Reading", cell: (r) => r.name, value: (r) => r.name, mobile: "title" },
    { id: "key", header: "Device type reading", cell: (r) => <span className="font-mono text-code">{r.key}</span>, value: (r) => r.key },
    { id: "unit", header: "Unit", cell: (r) => r.unit || "—", value: (r) => r.unit ?? "" },
    {
      id: "report",
      header: "Reported",
      cell: (r) =>
        `Sampled every ${Math.round(r.report.sample_ms / 1000)} s${r.report.deadband.kind === "percent" ? `, on a ${r.report.deadband.value}% change` : r.report.deadband.kind === "absolute" ? `, on a change of ${r.report.deadband.value}` : ", on any change"}`,
      value: (r) => r.report.sample_ms,
    },
    ...(current
      ? [{ id: "change", header: "Change", cell: (r: Reading) => (beforeReadings.has(r.key) ? "Kept" : "Added"), value: (r: Reading) => (beforeReadings.has(r.key) ? "kept" : "added") }]
      : []),
  ];
  return (
    <div className="flex flex-col gap-3">
      <p className="text-body">
        {pointMapSummary(map)}, reported at least every {Math.round(map.rhythm_seconds / 60)} minutes.
        {current && ` ${added} added and ${removed} removed against the current map.`}
      </p>
      <DataTable id="proposal-equipment" label="Proposed equipment" noun={["device", "devices"]} rows={map.equipment} rowKey={(e) => e.source_id} rowLabel={(e) => e.display_name || e.source_id} columns={equipmentColumns} empty="No equipment." />
      <DataTable id="proposal-readings" label="Proposed readings" noun={["reading", "readings"]} rows={map.readings} rowKey={(r) => r.key} rowLabel={(r) => r.name} columns={readingColumns} empty="No readings." />
    </div>
  );
}
