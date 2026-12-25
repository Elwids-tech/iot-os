import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import type { DeviceProfileParameter } from "@iot-os/api-client"
import { Alert, AlertDescription } from "@iot-os/ui/components/alert"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { api } from "../lib/api"
import { Confirm, LoadError } from "../components/forms"
import { SETS_KEY, ThresholdForm } from "./ThresholdForm"

/**
 * A reading's thresholds, edited over the panel that draws them (spec 048, FR-017): the
 * profile's, or this device's own where it has them.
 */
export function ThresholdDialog({
  org,
  profile,
  parameter,
  device,
  ownValues,
  onClose,
}: {
  org: string
  profile: { uuid: string; name: string }
  parameter: DeviceProfileParameter
  device: { uuid: string; name: string }
  /** The device has values of its own for this reading, which are the ones edited. */
  ownValues: boolean
  onClose: () => void
}) {
  const [dirty, setDirty] = useState(false)
  const [discard, setDiscard] = useState(false)
  const sets = useQuery({
    queryKey: [SETS_KEY, org, "profile", profile.uuid],
    queryFn: () => api.thresholds(org, { profile: profile.uuid }),
  })
  const of = sets.data?.filter((set) => set.parameter_uuid === parameter.uuid)
  const shared = of?.find((set) => !set.device_uuid)
  const stored = ownValues ? of?.find((set) => set.device_uuid === device.uuid) : shared

  return (
    <>
      <Dialog open onOpenChange={(open) => !open && (dirty ? setDiscard(true) : onClose())}>
        <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle>{parameter.label} thresholds</DialogTitle>
            <DialogDescription>
              {ownValues
                ? `${device.name}’s own values. Every panel that shows this device changes.`
                : `Set on ${profile.name}. Every panel that follows this reading changes, on this and other dashboards.`}
            </DialogDescription>
          </DialogHeader>
          {stored?.unit_changed && (
            <Alert>
              <AlertDescription>
                These were written in {stored.unit || "no unit"} and the reading is now in {parameter.unit || "no unit"}. Check the numbers
                and save.
              </AlertDescription>
            </Alert>
          )}
          {sets.error ? (
            <LoadError error={sets.error} what="the thresholds" onRetry={() => sets.refetch()} />
          ) : !sets.data ? (
            <Skeleton className="h-48 w-full" />
          ) : (
            <ThresholdForm
              key={stored?.revision ?? 0}
              org={org}
              profile={profile.uuid}
              parameter={parameter}
              device={ownValues ? device.uuid : undefined}
              stored={stored}
              inherited={ownValues ? shared : undefined}
              canManage
              onDirty={setDirty}
              onSaved={onClose}
              onCancel={onClose}
            />
          )}
        </DialogContent>
      </Dialog>
      <Confirm
        open={discard}
        title="Discard unsaved changes?"
        description={`Your changes to the thresholds of ${parameter.label} are not saved.`}
        action="Discard"
        onClose={() => setDiscard(false)}
        onConfirm={async () => onClose()}
      />
    </>
  )
}
