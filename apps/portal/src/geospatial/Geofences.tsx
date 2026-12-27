import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link, Route, Routes, useParams } from "react-router-dom"
import type { Geofence } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { DataTable, RowLink, type DataColumn } from "@iot-os/ui/components/data-table"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import { useUrlState } from "@iot-os/ui/hooks/use-url-state"
import { statusOf } from "@iot-os/ui/lib/status"
import { CollectionPage } from "@iot-os/ui/templates/collection-page"
import { MapPinIcon, PlusIcon } from "lucide-react"
import { LoadError } from "../components/forms"
import { everyPage } from "../devices/shared"
import { HierarchyTabs } from "../hierarchy/shared"
import { api } from "../lib/api"
import { GeofenceEditor } from "./GeofenceEditor"
import { useFenceAccess } from "./access"

export default function GeofenceRoutes() {
  return (
    <Routes>
      <Route index element={<GeofenceDirectory />} />
      <Route path="new" element={<FenceRoute />} />
      <Route path=":geofenceUuid" element={<FenceRoute />} />
    </Routes>
  )
}

/**
 * A fence's form is its own: going to another fence, or back to a new one, starts it over.
 * Not when a new fence gets its address with edits made while it was saved: those stay.
 */
function FenceRoute() {
  const { organizationUuid = "", geofenceUuid } = useParams()
  const at = `${organizationUuid}:${geofenceUuid ?? "new"}`
  const [form, setForm] = useState({ at, key: 0, becoming: "" })
  if (form.at !== at) setForm({ at, key: form.key + (at === form.becoming ? 0 : 1), becoming: "" })
  return <GeofenceEditor key={form.key} onBecoming={(uuid) => setForm((current) => ({ ...current, becoming: `${organizationUuid}:${uuid}` }))} />
}

const columns: DataColumn<Geofence>[] = [
  {
    id: "geofence",
    header: "Geofence",
    mobile: "title",
    sortable: true,
    searchable: true,
    value: (fence) => fence.name,
    cell: (fence) => <RowLink to={fence.uuid}>{fence.name}</RowLink>,
  },
  {
    id: "revision",
    header: "Revision",
    align: "end",
    value: (fence) => fence.revision,
    cell: (fence) => <span className="tabular-nums">{fence.revision}</span>,
  },
  {
    id: "devices",
    header: "Assigned devices",
    className: "max-w-md whitespace-normal",
    searchable: true,
    value: (fence) => fence.assignments.map((assignment) => assignment.device.name).join(", "),
    cell: (fence) =>
      fence.assignments.length ? (
        <span className="flex flex-wrap gap-x-4 gap-y-1">
          {fence.assignments.map((assignment) => {
            const { tone, label } = statusOf(assignment.status)
            return (
              <StatusMark key={assignment.uuid} tone={tone}>
                {assignment.device.name} <span className="text-meta text-muted-foreground">{label}</span>
              </StatusMark>
            )
          })}
        </span>
      ) : (
        <span className="text-muted-foreground">None</span>
      ),
  },
]

function GeofenceDirectory() {
  const { organizationUuid = "" } = useParams()
  const { mayChange } = useFenceAccess()
  const url = useUrlState()
  // Every page: the table searches by fence or device name over what it holds, and the API's search knows only fence names.
  // The third part is an object, which no search text of the pickers that share this key can equal.
  const query = useQuery({
    queryKey: ["geofences", organizationUuid, { every: true }],
    queryFn: () => everyPage((page) => api.geofences(organizationUuid, "", page)),
  })
  return (
    <CollectionPage
      title="Hierarchy"
      description="Geofences: boundaries that raise events when GPS devices enter or leave them."
      tabs={<HierarchyTabs org={organizationUuid} />}
      actions={
        mayChange && (
          <Button size="sm" asChild>
            <Link to="new">
              <PlusIcon data-icon="inline-start" />
              New geofence
            </Link>
          </Button>
        )
      }
    >
      <DataTable
        id="geofences"
        label="Geofences"
        noun={["geofence", "geofences"]}
        rows={query.data}
        rowKey={(fence) => fence.uuid}
        rowLabel={(fence) => fence.name}
        rowHref={(fence) => fence.uuid}
        columns={columns}
        defaultSort={[{ id: "geofence", desc: false }]}
        error={query.error ? <LoadError error={query.error} what="geofences" onRetry={() => query.refetch()} busy={query.isFetching} /> : undefined}
        search={{ label: "Search geofences", placeholder: "Search name or device", value: url.get("search"), onChange: (search) => url.set({ search }) }}
        empty={
          <EmptyState
            inset
            icon={<MapPinIcon />}
            title="No geofences yet"
            description="Draw a polygon and assign GPS devices to start monitoring boundary events."
          />
        }
      />
    </CollectionPage>
  )
}
