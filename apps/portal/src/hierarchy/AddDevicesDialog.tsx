import { useMemo, useState } from "react"
import { keepPreviousData, useQuery } from "@tanstack/react-query"
import type { Device, EntitySummary } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { DataTable, type DataColumn } from "@iot-os/ui/components/data-table"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@iot-os/ui/components/dialog"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { api } from "../lib/api"
import { RequestError } from "../components/forms"
import { EntityPicker } from "./EntityPicker"
import {
  PLACE_LIMIT,
  PlacementReview,
  allowedDevices,
  countOf,
  usePlaceDevices,
  usePlacementReview,
} from "./PlaceDevicesDialog"

type View = "unplaced" | "placed" | "all"
const placedParam: Record<View, "0" | "1" | undefined> = { unplaced: "0", placed: "1", all: undefined }

/**
 * Brings devices to one place: those not placed yet first, or devices of another place to
 * move here. Nothing changes until the change is reviewed under the list and confirmed.
 */
export function AddDevicesDialog({
  org,
  entity,
  onClose,
}: {
  org: string
  entity: Pick<EntitySummary, "uuid" | "name" | "path">
  onClose: () => void
}) {
  const [chosenView, setView] = useState<View | null>(null)
  const [search, setSearch] = useState("")
  const [from, setFrom] = useState<{ uuid: string; path: string } | null>(null)
  const [page, setPage] = useState(1)
  const [selected, setSelected] = useState<string[]>([])
  const counts = {
    unplaced: useCount(org, "0"),
    placed: useCount(org, "1"),
  }
  // Nothing left to place: the list opens on the devices that could be moved here.
  const view: View = chosenView ?? (counts.unplaced === 0 ? "placed" : "unplaced")
  const query = useQuery({
    queryKey: ["devices", org, "to-place", { view, search, from: from?.uuid, page }],
    queryFn: () =>
      api.devices(org, {
        search,
        lifecycle: "current",
        placed: placedParam[view],
        entity_uuid: view === "unplaced" ? undefined : from?.uuid,
        page,
        per_page: 25,
      }),
    placeholderData: keepPreviousData,
    enabled: chosenView !== null || counts.unplaced !== undefined,
  })
  const review = usePlacementReview(org, selected.length ? entity.uuid : undefined, selected)
  const place = usePlaceDevices(org, onClose)
  const change = review.data
  const changing = change ? change.placed + change.moved : 0
  const tooMany = selected.length > PLACE_LIMIT
  const verb = change && change.moved === 0 ? "Place" : change && change.placed === 0 ? "Move" : "Place or move"
  const again = (next: () => void) => {
    next()
    setPage(1)
  }

  const columns = useMemo<DataColumn<Device>[]>(
    () => [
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
      {
        id: "profile",
        header: "Profile",
        className: "max-w-48 truncate",
        cell: (device) => device.profile?.name ?? <span className="text-muted-foreground">None</span>,
      },
      {
        id: "place",
        header: "Now at",
        className: "max-w-64 truncate",
        cell: (device) =>
          device.entity?.uuid === entity.uuid ? (
            <span className="text-muted-foreground">Already here</span>
          ) : device.entity ? (
            <span title={device.entity.path}>{device.entity.path}</span>
          ) : (
            <span className="text-muted-foreground">Not placed</span>
          ),
      },
    ],
    [entity.uuid],
  )

  return (
    <Dialog open onOpenChange={(open) => !open && !place.isPending && onClose()}>
      <DialogContent className="flex max-h-[90dvh] flex-col sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle className="pr-6 leading-snug wrap-anywhere">Add devices to {entity.name}</DialogTitle>
          <DialogDescription className="wrap-anywhere">
            Choose devices that have no place yet, or move them here from another place. They go to {entity.path}.
          </DialogDescription>
        </DialogHeader>
        <div className="-mx-1 min-h-0 flex-1 overflow-y-auto px-1 py-1">
          <DataTable
            id="add-devices"
            label="Devices to add"
            noun={["device", "devices"]}
            rows={query.data?.data}
            rowKey={(device) => device.uuid}
            rowLabel={(device) => device.name}
            columns={columns}
            views={{
              label: "Which devices",
              value: view,
              options: [
                { value: "unplaced", label: "Not placed", count: counts.unplaced },
                { value: "placed", label: "At another place", count: counts.placed },
                { value: "all", label: "All" },
              ],
              onChange: (next) => again(() => setView(next as View)),
            }}
            search={{
              label: "Search devices",
              placeholder: "Search name or code",
              value: search,
              onChange: (next) => again(() => setSearch(next)),
            }}
            filters={
              view === "unplaced"
                ? undefined
                : [
                    {
                      id: "from",
                      label: "From",
                      options: from ? [{ value: from.uuid, label: from.path }] : [],
                      value: from ? [from.uuid] : [],
                      onChange: () => again(() => setFrom(null)),
                      control: (
                        <EntityPicker
                          org={org}
                          label="From a place, and below"
                          value={from?.uuid ?? ""}
                          selectedLabel={from?.path}
                          none="Anywhere"
                          placeholder="Anywhere"
                          onChange={(uuid, place) => again(() => setFrom(place ? { uuid, path: place.path } : null))}
                        />
                      ),
                    },
                  ]
            }
            filtered={Boolean(search || (view !== "unplaced" && from))}
            onReset={() =>
              again(() => {
                setSearch("")
                setFrom(null)
              })
            }
            error={query.error ? <RequestError error={query.error} /> : undefined}
            selectable
            canSelect={(device) => device.entity?.uuid !== entity.uuid}
            selection={{ value: selected, onChange: setSelected }}
            pagination={{ page, pageSize: 25, total: query.data?.meta.total ?? 0, onPageChange: setPage }}
            empty={
              <EmptyState
                inset
                title={view === "unplaced" ? "Every device has a place" : "No devices here"}
                description={view === "unplaced" ? "Look under At another place to move devices here." : undefined}
              />
            }
          />
        </div>
        {tooMany ? (
          <p role="alert" className="text-body text-destructive">
            Choose at most {PLACE_LIMIT} devices at a time.
          </p>
        ) : (
          selected.length > 0 && <PlacementReview review={review} />
        )}
        <RequestError error={place.error} />
        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose} disabled={place.isPending}>
            Cancel
          </Button>
          <Button
            type="button"
            disabled={!changing || tooMany || review.isFetching || place.isPending}
            onClick={() => place.mutate({ target: entity.uuid, devices: allowedDevices(selected, change) })}
          >
            {place.isPending ? "Saving…" : changing ? `${verb} ${countOf(changing)}` : "Place devices"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** How many current devices have a place, or have none. */
function useCount(org: string, placed: "0" | "1") {
  return useQuery({
    queryKey: ["devices", org, "placed-count", placed],
    queryFn: async () => (await api.devices(org, { lifecycle: "current", placed, per_page: 1 })).meta.total,
  }).data
}
