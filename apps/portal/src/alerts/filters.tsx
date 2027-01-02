import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import type { Alert as AlertItem } from "@iot-os/api-client";
import { Checkbox } from "@iot-os/ui/components/checkbox";
import type { DataFilter } from "@iot-os/ui/components/data-table";
import { Field, FieldLabel } from "@iot-os/ui/components/field";
import { SearchableSelect } from "@iot-os/ui/components/searchable-select";
import { SegmentedControl, SegmentedControlItem } from "@iot-os/ui/components/segmented-control";
import { EntityPicker } from "../hierarchy/EntityPicker";
import { api } from "../lib/api";
import { alertKinds, conditionOf, kindLabel, kindsOf, viewParams, type AlertCondition, type AlertRow } from "./model";

const conditionLabels: Record<AlertCondition, string> = { active: "Active", cleared: "Cleared", all: "All" };
const acknowledgements = [
  { value: "0", label: "Unacknowledged" },
  { value: "1", label: "Acknowledged" },
];

/**
 * The filters of the alerts list, the same on computers and phones (spec 056), and how the
 * assistant reads them. `params` is the page's address and `set` changes it.
 */
export function useAlertFilters({
  org,
  params,
  set,
  enabled,
  rows,
  phone = false,
}: {
  org: string;
  params: URLSearchParams;
  set: (values: Record<string, string | string[] | null | undefined>) => void;
  enabled: boolean;
  /** Loaded rows, which name a device or automation the pickers have not loaded. */
  rows: AlertRow[] | undefined;
  phone?: boolean;
}) {
  const grouped = params.get("view") !== "individual";
  const condition = conditionOf(params);
  const mine = params.get("assignee") === "me";
  const muted = params.get("muted") === "1";
  const device = params.get("device");
  const entity = params.get("entity");
  const workflow = params.get("workflow");
  const kinds = kindsOf(params);
  const acknowledged = params.get("acknowledged");
  const [deviceSearch, setDeviceSearch] = useState("");
  const [devicePage, setDevicePage] = useState(1);
  const devices = useQuery({
    queryKey: ["alert-device-options", org, deviceSearch, devicePage],
    queryFn: () => api.devices(org, { search: deviceSearch, page: devicePage }),
    enabled,
  });
  const placeEntity = useQuery({
    queryKey: ["entity", org, entity],
    queryFn: () => api.entity(org, entity!),
    enabled: enabled && Boolean(entity),
  });
  const [workflowSearch, setWorkflowSearch] = useState("");
  const [workflowPage, setWorkflowPage] = useState(1);
  const workflows = useQuery({
    queryKey: ["alert-workflow-options", org, workflowSearch, workflowPage],
    queryFn: () => api.dashboardWorkflows(org, workflowSearch, workflowPage, "all"),
    enabled,
  });

  const find = (named: (alert: AlertItem) => boolean) => (rows ?? []).find((row) => named(row.alert))?.alert;
  const filteredDevice =
    devices.data?.data.find((item) => item.uuid === device)?.name ?? find((alert) => alert.device_uuid === device)?.device_name ?? undefined;
  const filteredWorkflow =
    workflows.data?.data.find((item) => item.uuid === workflow)?.name ?? find((alert) => alert.workflow_uuid === workflow)?.workflow_name ?? undefined;
  const text = params.get("search") ?? "";
  const filters: DataFilter<AlertRow>[] = [
    ...(phone
      ? [
          {
            id: "show",
            label: "Show",
            options: [{ value: "all", label: "Active and cleared" }],
            value: condition === "all" ? ["all"] : [],
            onChange: () => set(viewParams("active")),
            control: (
              <div className="flex flex-col gap-1.5">
                <span aria-hidden="true" className="text-sm leading-snug font-medium">Show</span>
                <SegmentedControl
                  aria-label="Show"
                  value={condition}
                  onValueChange={(value) => value && set(viewParams(value as AlertCondition))}
                >
                  <SegmentedControlItem value="active">Active</SegmentedControlItem>
                  <SegmentedControlItem value="cleared">Cleared</SegmentedControlItem>
                  <SegmentedControlItem value="all">Both</SegmentedControlItem>
                </SegmentedControl>
              </div>
            ),
          } satisfies DataFilter<AlertRow>,
        ]
      : // A computer has no such view: an address that came from a phone says what it narrows.
        params.get("for") === "me"
        ? [{ id: "for", label: "Alerts", options: [{ value: "me", label: "For you" }], value: ["me"], onChange: () => set({ for: null }) } satisfies DataFilter<AlertRow>]
        : []),
    {
      id: "acknowledged",
      label: "Acknowledgement",
      anyLabel: "Any",
      options: acknowledgements,
      value: acknowledged === "0" || acknowledged === "1" ? [acknowledged] : [],
      onChange: (value) => set({ acknowledged: value[0] }),
    },
    {
      id: "kind",
      label: "Kind",
      anyLabel: "All kinds",
      multiple: true,
      options: alertKinds.map((kind) => ({ value: kind, label: kindLabel(kind) })),
      value: kinds,
      onChange: (value) => set({ kind: alertKinds.filter((kind) => value.includes(kind)) }),
    },
    {
      id: "device",
      label: "Device",
      options: device ? [{ value: device, label: filteredDevice ?? "One device" }] : [],
      value: device ? [device] : [],
      onChange: (value) => set({ device: value[0] }),
      control: (
        <SearchableSelect
          label="Device"
          className="w-full"
          value={device ?? ""}
          selectedLabel={device ? filteredDevice : "All devices"}
          options={[
            { value: "", label: "All devices" },
            ...(devices.data?.data ?? []).map((item) => ({ value: item.uuid, label: item.name })),
          ]}
          search={deviceSearch}
          onSearchChange={(value) => {
            setDeviceSearch(value);
            setDevicePage(1);
          }}
          page={devicePage}
          onPageChange={setDevicePage}
          hasNextPage={devicePage < (devices.data?.meta.last_page ?? 1)}
          loading={devices.isFetching}
          onChange={(value) => set({ device: value })}
        />
      ),
    },
    {
      id: "place",
      label: "Place",
      options: entity ? [{ value: entity, label: placeEntity.data?.path ?? "One place" }] : [],
      value: entity ? [entity] : [],
      onChange: (value) => set({ entity: value[0] }),
      control: (
        <EntityPicker
          org={org}
          label="Place, and below"
          className="w-full"
          value={entity ?? ""}
          selectedLabel={placeEntity.data?.path}
          none="Anywhere"
          placeholder="Anywhere"
          onChange={(value) => set({ entity: value })}
        />
      ),
    },
    {
      id: "workflow",
      label: "Workflow",
      options: workflow ? [{ value: workflow, label: filteredWorkflow ?? "One workflow" }] : [],
      value: workflow ? [workflow] : [],
      onChange: (value) => set({ workflow: value[0] }),
      control: (
        <SearchableSelect
          label="Workflow"
          className="w-full"
          value={workflow ?? ""}
          selectedLabel={workflow ? filteredWorkflow : "All workflows"}
          options={[
            { value: "", label: "All workflows" },
            ...(workflows.data?.data ?? []).map((item) => ({ value: item.uuid, label: item.name })),
          ]}
          search={workflowSearch}
          onSearchChange={(value) => {
            setWorkflowSearch(value);
            setWorkflowPage(1);
          }}
          page={workflowPage}
          onPageChange={setWorkflowPage}
          hasNextPage={workflowPage < (workflows.data?.meta.last_page ?? 1)}
          loading={workflows.isFetching}
          onChange={(value) => set({ workflow: value })}
        />
      ),
    },
    {
      id: "assignee",
      label: "Assignee",
      options: [{ value: "me", label: "Me" }],
      value: mine ? ["me"] : [],
      onChange: (value) => set({ assignee: value[0] }),
      control: (
        <Field orientation="horizontal" className="w-auto">
          <Checkbox
            id="alerts-mine"
            checked={mine}
            onCheckedChange={(checked) => set({ assignee: checked === true ? "me" : null })}
          />
          <FieldLabel htmlFor="alerts-mine" className="font-normal">
            Assigned to me
          </FieldLabel>
        </Field>
      ),
    },
    {
      id: "muted",
      label: "Muted",
      options: [{ value: "1", label: "Muted only" }],
      value: muted ? ["1"] : [],
      onChange: (value) => set({ muted: value[0] }),
      control: (
        <Field orientation="horizontal" className="w-auto">
          <Checkbox
            id="alerts-muted"
            checked={muted}
            onCheckedChange={(checked) => set({ muted: checked === true ? "1" : null })}
          />
          <FieldLabel htmlFor="alerts-muted" className="font-normal">
            Opened while muted
          </FieldLabel>
        </Field>
      ),
    },
    {
      id: "repeats",
      label: "Repeats",
      options: [{ value: "individual", label: "Individual" }],
      value: grouped ? [] : ["individual"],
      onChange: (value) => set({ view: value[0] }),
      control: (
        <div className="flex flex-col gap-1.5">
          <span aria-hidden="true" className="text-sm leading-snug font-medium">Repeats</span>
          <SegmentedControl
            aria-label="Repeats"
            value={grouped ? "grouped" : "individual"}
            onValueChange={(value) => value && set({ view: value === "grouped" ? null : value })}
          >
            <SegmentedControlItem value="grouped">Grouped</SegmentedControlItem>
            <SegmentedControlItem value="individual">Individual</SegmentedControlItem>
          </SegmentedControl>
        </div>
      ),
    },
  ];
  return {
    filters,
    /** What the assistant is told the list is narrowed to. */
    context: {
      Condition: conditionLabels[condition],
      ...(params.get("for") === "me" && { Alerts: "Only mine" }),
      ...(acknowledged === "0" && { Acknowledged: "Unacknowledged only" }),
      ...(acknowledged === "1" && { Acknowledged: "Acknowledged only" }),
      ...(mine && { Assignee: "Me" }),
      ...(muted && { Muted: "Only alerts that opened while muted" }),
      ...(text && { Search: text }),
      ...(device && filteredDevice && { Device: filteredDevice }),
      ...(entity && placeEntity.data && { Place: placeEntity.data.path }),
      ...(workflow && filteredWorkflow && { Automation: filteredWorkflow }),
      ...(kinds.length > 0 && { Kind: kinds.map(kindLabel).join(", ") }),
    } as Record<string, string>,
  };
}
