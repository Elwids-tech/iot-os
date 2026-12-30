import { useState } from "react"
import { keepPreviousData, useMutation, useQuery } from "@tanstack/react-query"
import type { Device } from "@iot-os/api-client"
import { DataTable, type DataColumn } from "@iot-os/ui/components/data-table"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { RequestError } from "../components/forms"
import { EntityPicker } from "../hierarchy/EntityPicker"
import { api } from "../lib/api"
import { LIMITS } from "./model"

const columns: DataColumn<Device>[] = [
  {
    id: "device",
    header: "Device",
    mobile: "title",
    hideable: false,
    className: "max-w-64",
    cell: (device) => (
      <span className="flex min-w-0 flex-col">
        <span className="truncate font-medium">{device.name}</span>
        <span className="truncate font-mono text-meta text-muted-foreground">{device.code}</span>
      </span>
    ),
  },
  { id: "profile", header: "Profile", className: "max-w-48 truncate", cell: (device) => device.profile?.name ?? <span className="text-muted-foreground">None</span> },
  {
    id: "place",
    header: "Place",
    className: "max-w-64 truncate",
    cell: (device) => (device.entity ? <span title={device.entity.path}>{device.entity.path}</span> : <span className="text-muted-foreground">Not placed</span>),
  },
]

/** Devices by name, or all of a place at once. A report has at most 30. */
export function DevicePicker({ org, value, onChange, maximum = LIMITS.devices }: { org: string; value: string[]; onChange: (devices: string[]) => void; maximum?: number }) {
  const [search, setSearch] = useState("")
  const [place, setPlace] = useState<{ uuid: string; path: string } | null>(null)
  const [page, setPage] = useState(1)
  const asked = { search, lifecycle: "current", entity_uuid: place?.uuid }
  const query = useQuery({
    queryKey: ["devices", org, "for-report", { search, place: place?.uuid, page }],
    queryFn: () => api.devices(org, { ...asked, page, per_page: 25 }),
    placeholderData: keepPreviousData,
  })
  const total = query.data?.meta.total ?? 0
  const everyone = useMutation({
    mutationFn: async () => (await api.devices(org, { ...asked, per_page: 100 })).data.map((device) => device.uuid),
    onSuccess: (found) => onChange([...new Set([...value, ...found])]),
  })
  const again = (next: () => void) => {
    next()
    setPage(1)
  }
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <DataTable
        id="report-devices"
        label="Devices for the report"
        noun={["device", "devices"]}
        rows={query.data?.data}
        rowKey={(device) => device.uuid}
        rowLabel={(device) => device.name}
        columns={columns}
        search={{ label: "Search devices", placeholder: "Search name or code", value: search, onChange: (next) => again(() => setSearch(next)) }}
        filters={[
          {
            id: "place",
            label: "Place",
            options: place ? [{ value: place.uuid, label: place.path }] : [],
            value: place ? [place.uuid] : [],
            onChange: () => again(() => setPlace(null)),
            control: (
              <EntityPicker
                org={org}
                label="At a place, and below"
                value={place?.uuid ?? ""}
                selectedLabel={place?.path}
                none="Anywhere"
                placeholder="Anywhere"
                onChange={(uuid, entity) => again(() => setPlace(entity ? { uuid, path: entity.path } : null))}
              />
            ),
          },
        ]}
        filtered={Boolean(search || place)}
        onReset={() =>
          again(() => {
            setSearch("")
            setPlace(null)
          })
        }
        error={query.error ? <RequestError error={query.error} /> : undefined}
        selectable
        canSelect={(device) => value.includes(device.uuid) || value.length < maximum}
        selection={{ value, onChange }}
        selectAll={{
          count: total,
          onSelect: () => everyone.mutate(),
          loading: everyone.isPending,
          note: total > maximum ? `More than ${maximum} match. Narrow the list to take them all.` : undefined,
        }}
        pagination={{ page, pageSize: 25, total, onPageChange: setPage }}
        empty={<EmptyState inset title="No devices yet" description="Add a device first. A report shows what devices measure." />}
      />
      <RequestError error={everyone.error} />
      {value.length > maximum && (
        <p role="alert" className="text-body text-destructive">
          A report covers at most {maximum} devices. {value.length} are chosen.
        </p>
      )}
    </div>
  )
}
