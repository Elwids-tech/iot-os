import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import type { GeofenceActivationBatch } from "@iot-os/api-client"
import { DataTable, type DataColumn } from "@iot-os/ui/components/data-table"
import { DropdownMenuItem } from "@iot-os/ui/components/dropdown-menu"
import { Panel, PanelActions, PanelContent, PanelDescription, PanelHeader, PanelTitle } from "@iot-os/ui/components/panel"
import { Status } from "@iot-os/ui/components/status-mark"
import { LoadError, RequestError } from "../components/forms"
import { api } from "../lib/api"
import { FenceDevice } from "./FenceDevice"

type Item = GeofenceActivationBatch["items"][number]

/** How the revision just saved reaches each of its devices; read again until every one has answered. */
export function GeofenceActivation({ org, fence, batch, deviceName, mayRetry }: {
  org: string
  fence: string
  batch: string
  deviceName: (uuid: string) => string | undefined
  mayRetry: boolean
}) {
  const cache = useQueryClient()
  const key = ["geofence-activation", org, fence, batch]
  const activation = useQuery({
    queryKey: key,
    queryFn: () => api.geofenceActivation(org, fence, batch),
    refetchInterval: (query) => (query.state.data?.status === "pending" ? 2_000 : false),
  })
  const retry = useMutation({
    mutationFn: (item: number) => api.retryGeofenceActivation(org, fence, batch, item),
    onSuccess: (result) => cache.setQueryData(key, result),
  })
  // What was read last stays below: it says it may be out of date.
  const problem = retry.error ?? (activation.data && activation.error)
  const columns: DataColumn<Item>[] = [
    {
      id: "device",
      header: "Device",
      hideable: false,
      mobile: "title",
      value: (item) => deviceName(item.device_uuid) ?? item.device_uuid,
      cell: (item) => <FenceDevice org={org} uuid={item.device_uuid} name={deviceName(item.device_uuid)} />,
    },
    {
      id: "change",
      header: "Change",
      hideable: false,
      cell: (item) => (item.target === "active" ? "Turn the rule on" : "Turn the rule off"),
    },
    { id: "status", header: "Status", hideable: false, mobile: "badge", cell: (item) => <Status value={item.status} /> },
    {
      id: "diagnostic",
      header: "Diagnostic",
      hideable: false,
      className: "max-w-md whitespace-normal",
      value: (item) => item.diagnostic,
      // Wraps on a phone's card too, where a long value is cut otherwise.
      cell: (item) => <span className="whitespace-normal text-muted-foreground">{item.diagnostic ?? "—"}</span>,
    },
  ]
  return (
    <Panel aria-labelledby="geofence-activation">
      <PanelHeader>
        <PanelTitle id="geofence-activation">Activation status</PanelTitle>
        {activation.data && (
          <>
            <PanelDescription>Revision {activation.data.geofence_revision} deploys independently to each device.</PanelDescription>
            <PanelActions>
              <Status value={activation.data.status} />
            </PanelActions>
          </>
        )}
      </PanelHeader>
      <PanelContent flush>
        {problem && (
          <div className="p-4">
            <RequestError error={problem} />
          </div>
        )}
        <DataTable
          id="geofence-activation"
          label="Activation by device"
          noun={["device", "devices"]}
          rows={activation.data?.items}
          rowKey={(item) => String(item.id)}
          rowLabel={(item) => deviceName(item.device_uuid) ?? item.device_uuid}
          columns={columns}
          error={
            activation.error && !activation.data ? (
              <LoadError error={activation.error} what="the activation status" onRetry={() => activation.refetch()} busy={activation.isFetching} />
            ) : undefined
          }
          rowActions={(item) =>
            mayRetry && item.status === "failed" ? (
              <DropdownMenuItem disabled={retry.isPending} onSelect={() => retry.mutate(item.id)}>
                Retry activation
              </DropdownMenuItem>
            ) : null
          }
        />
      </PanelContent>
    </Panel>
  )
}
