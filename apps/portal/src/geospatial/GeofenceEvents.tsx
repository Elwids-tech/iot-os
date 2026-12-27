import { useState } from "react"
import { keepPreviousData, useQuery } from "@tanstack/react-query"
import type { GeofenceEvent } from "@iot-os/api-client"
import { DataTable, type DataColumn } from "@iot-os/ui/components/data-table"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { Panel, PanelContent, PanelDescription, PanelHeader, PanelTitle } from "@iot-os/ui/components/panel"
import { Status } from "@iot-os/ui/components/status-mark"
import { HistoryIcon } from "lucide-react"
import { LoadError } from "../components/forms"
import { api } from "../lib/api"
import { FenceDevice } from "./FenceDevice"

/** The API's page size. */
const PAGE = 25

/** Every crossing and wandering transition of a fence, newest first. */
export function GeofenceEvents({ org, fence, deviceName }: {
  org: string
  fence: string
  deviceName: (uuid: string) => string | undefined
}) {
  const [page, setPage] = useState(1)
  const events = useQuery({
    queryKey: ["geofence-events", org, fence, page],
    queryFn: () => api.geofenceEvents(org, fence, page),
    placeholderData: keepPreviousData,
  })
  const columns: DataColumn<GeofenceEvent>[] = [
    { id: "event", header: "Event", hideable: false, mobile: "title", cell: (event) => <Status value={event.type} domain="geofence_event" /> },
    { id: "device", header: "Device", hideable: false, cell: (event) => <FenceDevice org={org} uuid={event.device_uuid} name={deviceName(event.device_uuid)} /> },
    { id: "time", header: "Time", hideable: false, align: "end", cell: (event) => <RelativeTime at={event.occurred_at} className="text-muted-foreground" /> },
  ]
  return (
    <Panel aria-labelledby="geofence-events">
      <PanelHeader>
        <PanelTitle id="geofence-events">Event history</PanelTitle>
        <PanelDescription>Boundary crossings and sustained wandering transitions.</PanelDescription>
      </PanelHeader>
      <PanelContent flush>
        <DataTable
          id="geofence-events"
          label="Geofence events"
          noun={["event", "events"]}
          rows={events.data?.data}
          rowKey={(event) => event.uuid}
          columns={columns}
          pagination={{
            page,
            pageSize: PAGE,
            total: events.data?.meta.total ?? 0,
            pageCount: events.data?.meta.last_page,
            onPageChange: setPage,
          }}
          error={
            events.error ? (
              <LoadError error={events.error} what="the events" onRetry={() => events.refetch()} busy={events.isFetching} />
            ) : undefined
          }
          empty={
            <EmptyState
              inset
              icon={<HistoryIcon />}
              title="No geofence events yet"
              description="An event is recorded each time an assigned device enters, leaves or wanders from the boundary."
            />
          }
        />
      </PanelContent>
    </Panel>
  )
}
