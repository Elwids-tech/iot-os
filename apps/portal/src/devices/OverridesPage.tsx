import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import type { DeviceOverride, OverrideDuration } from "@iot-os/api-client"
import { DataTable, RowLink, type DataColumn } from "@iot-os/ui/components/data-table"
import { DropdownMenuItem } from "@iot-os/ui/components/dropdown-menu"
import { DurationPicker } from "@iot-os/ui/components/duration-picker"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { SegmentedControl, SegmentedControlItem } from "@iot-os/ui/components/segmented-control"
import { Status } from "@iot-os/ui/components/status-mark"
import { formatDateTime } from "@iot-os/ui/lib/format"
import { CollectionPage } from "@iot-os/ui/templates/collection-page"
import { HandIcon } from "lucide-react"
import { Link } from "react-router-dom"
import { toast } from "sonner"
import { api } from "../lib/api"
import { Confirm, RequestError } from "../components/forms"
import { overrideBy, overrideDurations, overrideState, overrideUntil } from "../controls/overrides"
import { formatValue, useDeviceOrganization } from "./shared"

const rowKey = (override: DeviceOverride) => override.uuid ?? `${override.device.uuid}:${override.parameter_uuid}`

/**
 * Every piece of equipment that is out of automatic (spec 040 US4): what the platform
 * overrode, by whom and until when, what could not be released, and what was overridden
 * at the building itself.
 */
export function OverridesPage() {
  const { org, capabilities } = useDeviceOrganization()
  const cache = useQueryClient()
  const [state, setState] = useState<"open" | "ended">("open")
  const [releasing, setReleasing] = useState<DeviceOverride | null>(null)
  const overrides = useQuery({
    queryKey: ["overrides", org, state],
    queryFn: ({ signal }) => api.overrides(org, state, signal),
    refetchInterval: 10000,
    refetchIntervalInBackground: false,
  })
  const setDefault = useMutation({
    mutationFn: (duration: OverrideDuration) => api.setOverrideDuration(org, duration),
    onSuccess: () => {
      toast.success("Default duration saved")
      void cache.invalidateQueries({ queryKey: ["overrides", org] })
    },
    onError: (error) => toast.error(error instanceof Error ? error.message : "Could not save the default duration."),
  })
  const devicePath = (override: DeviceOverride) => `/organizations/${org}/devices/${override.device.uuid}/control`
  const columns: DataColumn<DeviceOverride>[] = [
    {
      id: "equipment",
      header: "Equipment",
      mobile: "title",
      sortable: true,
      value: (o) => o.device.name,
      cell: (o) => <RowLink to={devicePath(o)}>{o.device.name}</RowLink>,
    },
    {
      id: "point",
      header: "Point",
      className: "whitespace-normal",
      value: (o) => o.parameter_name,
      cell: (o) => (
        <span>
          {o.parameter_name}
          <span className="block text-meta text-muted-foreground">
            Set to {o.value_label ?? formatValue(o.value)} · automatic is {o.automatic_label ?? formatValue(o.automatic)}
          </span>
        </span>
      ),
    },
    {
      id: "state",
      header: "State",
      mobile: "badge",
      className: "whitespace-normal",
      value: (o) => overrideState(o),
      cell: (o) => (
        <div className="flex flex-col items-start gap-1">
          <Status value={overrideState(o)} domain="override" />
          {o.release_failed_at && !o.released_at && (
            <p className="max-w-sm text-meta text-muted-foreground">{o.release_failure}</p>
          )}
        </div>
      ),
    },
    {
      id: "by",
      header: "By",
      sortable: true,
      value: (o) => overrideBy(o),
      // An automation's override names the automation, with a way to it, and who approved it.
      cell: (o) =>
        o.automation ? (
          <span>
            <Link className="text-primary underline" to={`/organizations/${encodeURIComponent(org)}/automation/${encodeURIComponent(o.automation.uuid)}`}>
              {o.automation.name}
            </Link>
            , approved by {o.made_by?.name ?? "Former user"}
          </span>
        ) : (
          overrideBy(o)
        ),
    },
    {
      id: "since",
      header: "Since",
      sortable: true,
      value: (o) => o.started_at ?? o.seen_at ?? "",
      cell: (o) =>
        o.started_at ? (
          <RelativeTime at={o.started_at} />
        ) : (
          <span className="text-muted-foreground">
            Not known · read <RelativeTime at={o.seen_at} never="never" />
          </span>
        ),
    },
    state === "open"
      ? { id: "until", header: "Releases", className: "whitespace-normal", value: (o) => o.release_at ?? "", cell: (o) => overrideUntil(o) }
      : {
          id: "ended",
          header: "Ended",
          sortable: true,
          value: (o) => o.released_at ?? "",
          cell: (o) => (
            <span>
              {o.released_at ? formatDateTime(o.released_at) : ""}
              {o.released_by && <span className="block text-meta text-muted-foreground">By {o.released_by.name}</span>}
            </span>
          ),
        },
  ]
  const fallback = overrides.data?.meta.default_duration ?? "four_hours"
  return (
    <CollectionPage
      title="Overrides"
      description="What is out of automatic, by whom and until when."
      actions={
        <div className="flex flex-wrap items-center gap-2">
          <label htmlFor="override-default" className="text-meta text-muted-foreground">
            Offered first
          </label>
          <DurationPicker
            id="override-default"
            size="sm"
            value={fallback}
            disabled={!capabilities.manage || setDefault.isPending || !overrides.data}
            onValueChange={(next) => setDefault.mutate(next as OverrideDuration)}
            options={overrideDurations.map(({ seconds: _seconds, ...option }) => option)}
          />
        </div>
      }
    >
      <DataTable
        id="overrides"
        label="Overrides"
        noun={["override", "overrides"]}
        rows={overrides.data?.data}
        rowKey={rowKey}
        rowLabel={(o) => `${o.device.name}, ${o.parameter_name}`}
        columns={columns}
        error={overrides.error ? <RequestError error={overrides.error} /> : undefined}
        refreshSeconds={10}
        rowActions={(o) =>
          state === "open" && o.can_release && !o.releasing ? (
            <DropdownMenuItem onSelect={() => setReleasing(o)}>Release to automatic</DropdownMenuItem>
          ) : null
        }
        toolbar={
          <SegmentedControl aria-label="Which overrides" value={state} onValueChange={(next) => setState(next as "open" | "ended")}>
            <SegmentedControlItem value="open">Out of automatic</SegmentedControlItem>
            <SegmentedControlItem value="ended">Ended</SegmentedControlItem>
          </SegmentedControl>
        }
        empty={
          <EmptyState
            inset
            icon={<HandIcon />}
            title={state === "open" ? "Nothing is overridden" : "No override has ended yet"}
            description={
              state === "open"
                ? "Equipment taken out of automatic from a device's Control tab, or at the building, is listed here until it is put back."
                : undefined
            }
          />
        }
      />
      <Confirm
        open={Boolean(releasing)}
        title={`Release ${releasing?.device.name ?? "this override"}?`}
        description={
          releasing
            ? `Sends ${releasing.automatic_label ?? formatValue(releasing.automatic)} to ${releasing.parameter_name}, which puts the equipment back in automatic. The override ends when the building reports it.`
            : ""
        }
        action="Release"
        destructive={false}
        onClose={() => setReleasing(null)}
        onConfirm={async () => {
          if (releasing) await api.releaseOverride(org, releasing.device.uuid, releasing.parameter_uuid)
          await overrides.refetch()
        }}
      />
    </CollectionPage>
  )
}
