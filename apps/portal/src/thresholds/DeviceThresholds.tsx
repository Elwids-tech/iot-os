import { ColorMark } from "@iot-os/ui/components/color-mark"
import { LEVEL_COLORS, bandColor } from "../dashboards/model"
import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "react-router-dom"
import type { DeviceDetail, DeviceProfileParameter, EffectiveThreshold } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { api } from "../lib/api"
import { Confirm, EditorSheet, LoadError } from "../components/forms"
import { appliedParameters } from "../dashboards/model"
import { useEffectiveThresholds } from "../dashboards/thresholds"
import { deviceProfile, profilePath, useDeviceOrganization } from "../devices/shared"
import { levelOf, summaryOf, thresholdKind } from "./model"
import { SETS_KEY, ThresholdForm, useForgetThresholds } from "./ThresholdForm"

/** What applies to each reading of one device, by parameter. */
export function useDeviceThresholds(org: string, device: DeviceDetail) {
  const rows = useEffectiveThresholds(org, deviceProfile(device) ? [device.uuid] : [])
  return new Map((rows[0]?.thresholds ?? []).map((row) => [row.parameter_uuid, row]))
}

/** A reading's ranges in a line, and the one its current value is in. */
export function ThresholdCell({ effective, value }: { effective?: EffectiveThreshold; value: unknown }) {
  if (!effective) return <span className="text-muted-foreground">—</span>
  if (effective.kind === "counter" || effective.unit_changed)
    return <span className="text-meta text-muted-foreground">{effective.unit_changed ? "Written in another unit" : "Use limits"}</span>
  const now = levelOf(effective.definition, value)
  return (
    <span className="flex min-w-0 flex-col">
      {/* The range's own colour and name. */}
      {now && (
        <span className="inline-flex items-center gap-1.5 whitespace-nowrap">
          <ColorMark color={bandColor(now.color ?? LEVEL_COLORS[now.level])} />
          {now.label}
        </span>
      )}
      <span className="text-meta whitespace-normal text-muted-foreground">{summaryOf(effective.definition, effective.unit)}</span>
      {effective.source === "device" && <span className="text-meta text-muted-foreground">This device’s own values</span>}
    </span>
  )
}

/** The readings of a device that can have thresholds here, and whether this person may set them. */
export function useThresholdReadings(device: DeviceDetail) {
  const organization = useDeviceOrganization()
  const readings = deviceProfile(device)
    ? appliedParameters(device).filter((parameter) => {
        const kind = thresholdKind(parameter)
        return kind && kind !== "counter"
      })
    : []
  return {
    readings,
    canManage: (organization.query.data?.capabilities?.thresholds?.manage ?? false) && device.lifecycle !== "archived",
  }
}

/**
 * One device's values for a reading, starting from what it follows now, and the way back
 * to the profile's (spec 048, story 6). Opened from the reading's row on the Overview.
 */
export function DeviceThresholdSheet({
  org,
  device,
  parameter,
  effective,
  onClose,
}: {
  org: string
  device: DeviceDetail
  parameter: DeviceProfileParameter
  /** What applies to the reading now. */
  effective?: EffectiveThreshold
  onClose: () => void
}) {
  const profile = deviceProfile(device)!
  const [dirty, setDirty] = useState(false)
  const [removing, setRemoving] = useState(false)
  const forget = useForgetThresholds(org)
  const sets = useQuery({
    queryKey: [SETS_KEY, org, "profile", profile.uuid],
    queryFn: () => api.thresholds(org, { profile: profile.uuid }),
  })
  const of = sets.data?.filter((set) => set.parameter_uuid === parameter.uuid)
  const stored = of?.find((set) => set.device_uuid === device.uuid)

  return (
    <>
      <EditorSheet
        title={`${parameter.label} on ${device.name}`}
        description={
          effective?.source === "device"
            ? "This device has its own values. Changes to the profile’s do not reach it."
            : effective
              ? `Follows ${profile.name} now. Saving gives this device its own values.`
              : "None set yet. These values apply to this device only."
        }
        dirty={dirty}
        onClose={onClose}
      >
        <div className="overflow-y-auto p-6">
          {sets.isPending && <Skeleton className="h-48 w-full" />}
          {!sets.data && <LoadError error={sets.error} what="the thresholds" onRetry={() => sets.refetch()} busy={sets.isFetching} />}
          {sets.data && (
            <ThresholdForm
              key={stored?.revision ?? 0}
              org={org}
              profile={profile.uuid}
              parameter={parameter}
              device={device.uuid}
              stored={stored}
              inherited={of?.find((set) => !set.device_uuid)}
              canManage
              actions={
                stored && (
                  <Button type="button" size="sm" variant="ghost" onClick={() => setRemoving(true)}>
                    Follow the profile
                  </Button>
                )
              }
              onDirty={setDirty}
              onSaved={onClose}
              onCancel={onClose}
            />
          )}
          {/* Leaving would lose what is not saved. */}
          {!dirty && (
            <Button asChild size="sm" variant="link" className="mt-4 px-0">
              <Link to={`${profilePath(org, profile.uuid)}/thresholds`}>Thresholds of every {profile.name}</Link>
            </Button>
          )}
        </div>
      </EditorSheet>
      <Confirm
        open={removing}
        title={`Follow the profile for ${parameter.label}?`}
        description={`${device.name}'s own values are removed.`}
        action="Follow the profile"
        onClose={() => setRemoving(false)}
        onConfirm={async () => {
          await api.deleteThresholds(org, stored!.uuid)
          await forget()
          onClose()
        }}
      />
    </>
  )
}
