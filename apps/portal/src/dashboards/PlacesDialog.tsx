import { useState } from "react"
import { Link } from "react-router-dom"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { XIcon } from "lucide-react"
import type { Dashboard } from "@iot-os/api-client"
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
import { EntityPicker } from "../hierarchy/EntityPicker"
import { hierarchyPath } from "../hierarchy/shared"

/** The places of the hierarchy whose pages show a dashboard; each change is saved at once. */
export function PlacesDialog({
  org,
  dashboard,
  onClose,
}: {
  org: string
  dashboard: Pick<Dashboard, "uuid" | "name" | "access">
  onClose: () => void
}) {
  const client = useQueryClient()
  const [adding, setAdding] = useState(0)
  const places = useQuery({
    queryKey: ["dashboard-places", org, dashboard.uuid],
    queryFn: () => api.dashboardPlaces(org, dashboard.uuid),
  })
  const change = useMutation({
    mutationFn: async ({ place, attach }: { place: string; attach: boolean }) => {
      if (attach) await api.attachDashboards(org, place, [dashboard.uuid])
      else await api.detachDashboard(org, place, dashboard.uuid)
    },
    onSuccess: () =>
      Promise.all([
        client.invalidateQueries({ queryKey: ["dashboard-places", org] }),
        client.invalidateQueries({ queryKey: ["entity", org] }),
      ]),
    // The picker starts empty for the next place.
    onSettled: () => setAdding((n) => n + 1),
  })
  const shown = new Set(places.data?.map((place) => place.uuid))
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="pr-6 leading-snug wrap-anywhere">Places showing {dashboard.name}</DialogTitle>
          <DialogDescription>
            The dashboard shows under Dashboards on each place's page.
            {dashboard.access === "restricted" && " Only the people it is shared with see it there."}
          </DialogDescription>
        </DialogHeader>
        <div className="flex min-w-0 flex-col gap-4">
          {places.data ? (
            places.data.length ? (
              <ul className="flex max-h-64 flex-col divide-y overflow-y-auto rounded-box border">
                {places.data.map((place) => (
                  <li key={place.uuid} className="flex items-center justify-between gap-2 py-1 pr-1 pl-3">
                    <Link className="min-w-0 text-body wrap-anywhere underline-offset-4 hover:underline" to={`${hierarchyPath(org, place.uuid)}/dashboards`}>
                      {place.path}
                    </Link>
                    <Button
                      size="icon-sm"
                      variant="ghost"
                      aria-label={`Take it off ${place.path}`}
                      disabled={change.isPending}
                      onClick={() => change.mutate({ place: place.uuid, attach: false })}
                    >
                      <XIcon />
                    </Button>
                  </li>
                ))}
              </ul>
            ) : (
              <p className="text-body text-muted-foreground">It is on no place yet.</p>
            )
          ) : (
            !places.error && <Skeleton className="h-10 w-full" />
          )}
          <EntityPicker
            key={adding}
            org={org}
            label="Add a place"
            value=""
            placeholder="Search a site, line, room…"
            accept={(entity) => !shown.has(entity.uuid)}
            disabled={change.isPending}
            onChange={(uuid) => uuid && change.mutate({ place: uuid, attach: true })}
          />
          <RequestError error={places.error ?? change.error} />
        </div>
        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose}>
            Close
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
