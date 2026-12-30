import { useMemo, useState, type ReactNode } from "react"
import { useNavigate } from "react-router-dom"
import { useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import type { DevicePlacementChange } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@iot-os/ui/components/dialog"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { api } from "../lib/api"
import { RequestError } from "../components/forms"
import { EntityPicker } from "./EntityPicker"
import { placementLines, placesNow } from "./model"
import { hierarchyPath, refreshHierarchy, useEntityTypes } from "./shared"

/** A device to place, as a list has it. */
export type PlaceableDevice = { uuid: string; name: string; entity?: { uuid: string; path: string } | null }

/** The most devices one change places. */
export const PLACE_LIMIT = 500

export const countOf = (n: number) => `${n.toLocaleString()} ${n === 1 ? "device" : "devices"}`

/** What the change does, asked of the server: undefined target for not chosen yet, null for out of the hierarchy. */
export function usePlacementReview(org: string, target: string | null | undefined, devices: string[]) {
  return useQuery({
    queryKey: ["entities", org, "device-placement-review", target, devices],
    queryFn: ({ signal }) => api.reviewDevicePlacements(org, target ?? null, devices, signal),
    enabled: target !== undefined && devices.length > 0 && devices.length <= PLACE_LIMIT,
    gcTime: 0,
    retry: false,
  })
}

/** Places what the review allows, then refreshes every list that shows a place. */
export function usePlaceDevices(org: string, onPlaced: (change: DevicePlacementChange) => void) {
  const client = useQueryClient()
  const navigate = useNavigate()
  return useMutation({
    mutationFn: ({ target, devices }: { target: string | null; devices: string[] }) => api.placeDevices(org, target, devices),
    onSuccess: async (change) => {
      onPlaced(change)
      const place = change.entity
      const changed = change.placed + change.moved + change.removed
      if (place)
        toast.success(`${countOf(changed)} ${change.placed ? "placed at" : "moved to"} ${place.path}`, {
          action: { label: "Open", onClick: () => navigate(`${hierarchyPath(org, place.uuid)}/devices`) },
        })
      else toast.success(`${countOf(changed)} taken out of the hierarchy`)
      await refreshPlacements(client, org)
    },
  })
}

function refreshPlacements(client: QueryClient, org: string) {
  return Promise.all([
    refreshHierarchy(client, org),
    client.invalidateQueries({ queryKey: ["devices", org] }),
    client.invalidateQueries({ queryKey: ["device", org] }),
  ])
}

/** The change in sentences, while it is being worked out, or why it cannot be made. */
export function PlacementReview({ review }: { review: ReturnType<typeof usePlacementReview> }) {
  let body: ReactNode = null
  if (review.error) body = <RequestError error={review.error} />
  else if (review.data)
    body = (
      <ul className="flex list-disc flex-col gap-1 pl-5">
        {placementLines(review.data).map((line) => (
          <li key={line} className="wrap-anywhere">
            {line}
          </li>
        ))}
      </ul>
    )
  else
    body = (
      <div className="flex flex-col gap-2" aria-busy="true">
        <Skeleton className="h-4 w-3/4" />
        <Skeleton className="h-4 w-1/2" />
      </div>
    )
  return (
    <section aria-label="What changes" aria-live="polite" className="max-h-48 shrink-0 overflow-y-auto rounded-box bg-sunken p-3 text-body">
      {body}
    </section>
  )
}

/** The devices a reviewed change can place, without those it refuses. */
export function allowedDevices(devices: string[], change: DevicePlacementChange | undefined) {
  const refused = new Set(change?.refused.map((device) => device.uuid))
  return devices.filter((uuid) => !refused.has(uuid))
}

/**
 * Places devices in the hierarchy, moves them from where they are, or with `remove` takes
 * them out of it: where they are now, where they go, what that changes, then the change.
 */
export function PlaceDevicesDialog({
  org,
  devices,
  remove = false,
  onClose,
  onPlaced,
}: {
  org: string
  devices: PlaceableDevice[]
  remove?: boolean
  onClose: () => void
  /** Called once the devices are placed, e.g. to clear the selection. */
  onPlaced?: () => void
}) {
  const types = useEntityTypes(org)
  const holdsDevices = new Set((types.data?.data ?? []).filter((type) => type.accepts_devices).map((type) => type.key))
  const [target, setTarget] = useState<{ uuid: string; path: string } | null>(null)
  const uuids = useMemo(() => devices.map((device) => device.uuid), [devices])
  const review = usePlacementReview(org, remove ? null : target?.uuid, uuids)
  const place = usePlaceDevices(org, () => {
    onPlaced?.()
    onClose()
  })
  const change = review.data
  const changing = change ? change.placed + change.moved + change.removed : 0
  const now = placesNow(devices)
  const moving = devices.every((device) => device.entity)
  const what = devices.length === 1 ? devices[0]!.name : countOf(devices.length)
  const verb = remove ? "Take out" : moving ? "Move" : "Place"
  return (
    <Dialog open onOpenChange={(open) => !open && !place.isPending && onClose()}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="pr-6 leading-snug wrap-anywhere">
            {remove ? `Take ${what} out of the hierarchy` : `${verb} ${what} in the hierarchy`}
          </DialogTitle>
          <DialogDescription>
            {remove
              ? "Lists, alerts and dashboards that follow a place stop covering them."
              : "Devices keep their data and history. Their readings get paths at the new place."}
          </DialogDescription>
        </DialogHeader>
        <div className="flex min-w-0 flex-col gap-4">
          <div className="flex flex-col gap-1.5">
            <h3 className="text-body font-medium">Now</h3>
            <ul className="flex max-h-32 flex-col gap-1 overflow-y-auto text-body">
              {now.map(({ place, devices: there }) => (
                <li key={place ?? ""} className="flex items-baseline justify-between gap-3">
                  <span className={place ? "min-w-0 wrap-anywhere" : "text-muted-foreground"}>{place ?? "Not placed"}</span>
                  {devices.length > 1 && <span className="shrink-0 text-muted-foreground tabular-nums">{countOf(there)}</span>}
                </li>
              ))}
            </ul>
          </div>
          {!remove && (
            <EntityPicker
              org={org}
              label={moving ? "Move to" : "Place at"}
              value={target?.uuid ?? ""}
              selectedLabel={target?.path}
              placeholder="Search a site, line, room…"
              accept={(entity) => !types.data || holdsDevices.has(entity.type.key)}
              onChange={(uuid, entity) => {
                setTarget(entity ? { uuid, path: entity.path } : null)
                place.reset()
              }}
            />
          )}
          {(remove || target) && <PlacementReview review={review} />}
          <RequestError error={place.error} />
        </div>
        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose} disabled={place.isPending}>
            Cancel
          </Button>
          <Button
            type="button"
            disabled={!changing || review.isFetching || place.isPending}
            onClick={() => place.mutate({ target: remove ? null : target!.uuid, devices: allowedDevices(uuids, change) })}
          >
            {place.isPending ? "Saving…" : changing ? `${verb} ${countOf(changing)}` : verb}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
