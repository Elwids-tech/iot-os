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
import { deviceProfile, profilePath, Section, useDeviceOrganization } from "../devices/shared"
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
    </span>
  )
}

/**
 * The device page's thresholds: where each reading's come from, and the values this
 * device has of its own (spec 048, story 6).
 */
export function DeviceThresholds({ org, device }: { org: string; device: DeviceDetail }) {
  const organization = useDeviceOrganization()
  const canManage = (organization.query.data?.capabilities?.thresholds?.manage ?? false) && device.lifecycle !== "archived"
  const effective = useDeviceThresholds(org, device)
  const profile = deviceProfile(device)
  const readings = appliedParameters(device).filter((parameter) => {
    const kind = thresholdKind(parameter)
    return kind && kind !== "counter"
  })
  const [editing, setEditing] = useState<DeviceProfileParameter>()
  const [removing, setRemoving] = useState<EffectiveThreshold>()
  const forget = useForgetThresholds(org)
  if (!organization.capabilities.view || !profile || !readings.length) return null
  // A reading with nothing set is listed only for someone who could set it.
  const listed = readings.filter((parameter) => effective.has(parameter.uuid) || canManage)
  if (!listed.length) return null

  return (
    <Section title="Thresholds">
      <ul className="flex flex-col divide-y">
        {listed.map((parameter) => {
          const applies = effective.get(parameter.uuid)
          const own = applies?.source === "device"
          return (
            <li key={parameter.uuid} className="flex flex-col gap-1 py-2 first:pt-0 last:pb-0">
              <span className="font-medium">{parameter.label}</span>
              <span className="text-meta text-muted-foreground">
                {!applies ? "None set" : own ? "This device's own values" : `Follows ${profile.name}`}
              </span>
              {canManage && (
                <span className="flex flex-wrap gap-2">
                  <Button size="sm" variant="outline" aria-label={`${own ? "Change" : "Use different values for"} ${parameter.label}`} onClick={() => setEditing(parameter)}>
                    {own ? "Change" : applies ? "Use different values" : "Set for this device"}
                  </Button>
                  {own && (
                    <Button size="sm" variant="ghost" aria-label={`Follow the profile for ${parameter.label}`} onClick={() => setRemoving(applies)}>
                      Follow the profile
                    </Button>
                  )}
                </span>
              )}
            </li>
          )
        })}
      </ul>
      <Button asChild size="sm" variant="link" className="mt-2 px-0">
        <Link to={`${profilePath(org, profile.uuid)}/thresholds`}>Thresholds of every {profile.name}</Link>
      </Button>
      {editing && (
        <DeviceEditor org={org} profile={profile.uuid} device={device} parameter={editing} canManage={canManage} onClose={() => setEditing(undefined)} />
      )}
      <Confirm
        open={Boolean(removing)}
        title={`Follow the profile for ${removing?.parameter_label}?`}
        description={`${device.name}'s own values are removed.`}
        action="Follow the profile"
        onClose={() => setRemoving(undefined)}
        onConfirm={async () => {
          await api.deleteThresholds(org, removing!.set_uuid)
          await forget()
          setRemoving(undefined)
        }}
      />
    </Section>
  )
}

/** One device's values for a reading, starting from what it follows now. */
function DeviceEditor({
  org,
  profile,
  device,
  parameter,
  canManage,
  onClose,
}: {
  org: string
  profile: string
  device: DeviceDetail
  parameter: DeviceProfileParameter
  canManage: boolean
  onClose: () => void
}) {
  const [dirty, setDirty] = useState(false)
  const sets = useQuery({
    queryKey: [SETS_KEY, org, "profile", profile],
    queryFn: () => api.thresholds(org, { profile }),
  })
  const of = sets.data?.filter((set) => set.parameter_uuid === parameter.uuid)
  const stored = of?.find((set) => set.device_uuid === device.uuid)

  return (
    <EditorSheet title={`${parameter.label} on ${device.name}`} description="These values apply to this device only." dirty={dirty} onClose={onClose}>
      <div className="overflow-y-auto p-6">
        {sets.isPending && <Skeleton className="h-48 w-full" />}
        {!sets.data && <LoadError error={sets.error} what="the thresholds" onRetry={() => sets.refetch()} busy={sets.isFetching} />}
        {sets.data && (
          <ThresholdForm
            key={stored?.revision ?? 0}
            org={org}
            profile={profile}
            parameter={parameter}
            device={device.uuid}
            stored={stored}
            inherited={of?.find((set) => !set.device_uuid)}
            canManage={canManage}
            onDirty={setDirty}
            onSaved={onClose}
            onCancel={onClose}
          />
        )}
      </div>
    </EditorSheet>
  )
}
