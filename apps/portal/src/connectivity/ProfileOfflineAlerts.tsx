import { useMemo, useState, type ReactNode } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import type { ProfileConnectivity, ReportingCheckEntry } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { DataTable, RowLink, type DataColumn } from "@iot-os/ui/components/data-table"
import { Panel, PanelActions, PanelContent, PanelDescription, PanelHeader, PanelTitle } from "@iot-os/ui/components/panel"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { BellOffIcon } from "lucide-react"
import { LoadError, RequestError } from "../components/forms"
import { formatDuration } from "../devices/model"
import { devicePath, useDeviceOrganization } from "../devices/shared"
import { api } from "../lib/api"
import { useUnsaved } from "../lib/unsaved"
import { useStudio } from "../profiles/use-studio"
import { durationDraft, afterUnits } from "./model"
import { MuteDialog, TargetMuteNotice } from "./Mutes"
import { OfflineSettingsFields } from "./OfflineSettingsFields"
import { useOfflineDraft } from "./useOfflineDraft"

/** The profile page's Offline alerts tab: saved on its own, without a new version (spec 018, US5). */
export default function ProfileOfflineAlerts() {
  const { org, profile } = useStudio()
  const canManage = useDeviceOrganization().capabilities.manage
  const [muting, setMuting] = useState(false)
  const query = useQuery({
    queryKey: ["profile-connectivity", org, profile.uuid],
    queryFn: ({ signal }) => api.profileConnectivity(org, profile.uuid, signal),
  })
  const target = { type: "profile", uuid: profile.uuid, name: profile.name } as const
  if (!query.data)
    return query.error ? (
      <LoadError error={query.error} what="the offline settings" onRetry={() => query.refetch()} busy={query.isFetching} />
    ) : (
      <Skeleton className="h-96 w-full max-w-3xl" />
    )
  return (
    <div className="flex min-w-0 max-w-3xl flex-col gap-(--panel-gap)">
      <TargetMuteNotice org={org} target={target} canManage={canManage} />
      <Settings org={org} profile={profile.uuid} data={query.data} canManage={canManage} onMute={() => setMuting(true)} />
      {muting && <MuteDialog org={org} target={target} onClose={() => setMuting(false)} />}
    </div>
  )
}

function Settings({
  org,
  profile,
  data,
  canManage,
  onMute,
}: {
  org: string
  profile: string
  data: ProfileConnectivity
  canManage: boolean
  onMute: () => void
}) {
  const cache = useQueryClient()
  const key = ["profile-connectivity", org, profile]
  const form = useOfflineDraft(
    data,
    async ({ revision, settings }) => {
      const saved = await api.saveProfileConnectivity(org, profile, { revision, ...settings })
      cache.setQueryData(key, saved)
      void cache.invalidateQueries({ queryKey: ["device-connectivity", org] })
      return saved
    },
    () => cache.fetchQuery({ queryKey: key, queryFn: () => api.profileConnectivity(org, profile), staleTime: 0 }),
  )
  useUnsaved(form.dirty)
  const check = data.reporting_check
  const suggested = Math.max(0, ...check.devices.map((device) => device.suggested_offline_after_seconds))
  return (
    <>
      <Panel aria-labelledby="offline-settings">
        <PanelHeader>
          <PanelTitle id="offline-settings">Offline detection</PanelTitle>
          <PanelDescription>
            {data.devices_total === 0
              ? "No device uses this profile yet"
              : data.devices_overriding > 0
                ? `${data.devices_overriding.toLocaleString()} of ${data.devices_total.toLocaleString()} ${data.devices_total === 1 ? "device has" : "devices have"} settings of their own`
                : data.devices_total === 1
                  ? "1 device follows these"
                  : `${data.devices_total.toLocaleString()} devices follow these`}
          </PanelDescription>
          {canManage && (
            <PanelActions>
              <Button size="sm" variant="outline" onClick={onMute}>
                <BellOffIcon data-icon="inline-start" />
                Mute…
              </Button>
            </PanelActions>
          )}
        </PanelHeader>
        <PanelContent>
          <form
            className="flex flex-col gap-4"
            onSubmit={(event) => {
              event.preventDefault()
              void form.submit()
            }}
          >
            <OfflineSettingsFields
              draft={form.draft}
              onChange={form.setDraft}
              inherited={data.defaults}
              from="Default"
              errors={form.errors}
              disabled={!canManage || form.busy}
            />
            <RequestError error={form.error}>
              {form.stale && (
                <Button type="button" size="sm" variant="outline" className="mt-2" onClick={() => void form.reload()}>
                  Load the saved settings
                </Button>
              )}
            </RequestError>
            {canManage ? (
              <div className="flex flex-wrap items-center gap-2 border-t pt-3">
                <Button type="submit" size="sm" disabled={!form.dirty || form.busy}>
                  {form.busy ? "Saving…" : "Save offline settings"}
                </Button>
                {form.dirty && (
                  <Button type="button" size="sm" variant="outline" disabled={form.busy} onClick={form.reset}>
                    Cancel
                  </Button>
                )}
                <span className="ml-auto text-meta text-muted-foreground">Takes effect when saved. No publish needed.</span>
              </div>
            ) : (
              <p className="border-t pt-3 text-meta text-muted-foreground">You can see these settings but not change them.</p>
            )}
          </form>
        </PanelContent>
      </Panel>
      {!check.available ? (
        <p className="text-meta text-muted-foreground">
          How often the devices report is not known right now, so Offline after could not be checked against it.
        </p>
      ) : (
        check.total > 0 && (
          <TooShort
            org={org}
            check={check}
            action={
              canManage && (
                <Button
                  size="sm"
                  variant="outline"
                  disabled={form.busy}
                  onClick={() => form.setDraft({ ...form.draft, after: durationDraft(suggested, afterUnits) })}
                >
                  Fill in {formatDuration(suggested)}
                </Button>
              )
            }
          />
        )
      )}
    </>
  )
}

/** The devices that would be called offline between two readings (FR-004a). */
function TooShort({ org, check, action }: { org: string; check: ProfileConnectivity["reporting_check"]; action: ReactNode }) {
  const columns = useMemo<DataColumn<ReportingCheckEntry>[]>(
    () => [
      {
        id: "device",
        header: "Device",
        hideable: false,
        mobile: "title",
        value: (device) => device.name,
        cell: (device) => <RowLink to={`${devicePath(org, device.device_uuid)}/connectivity`}>{device.name}</RowLink>,
      },
      {
        id: "reports",
        header: "Reports about every",
        hideable: false,
        align: "end",
        mobile: "meta",
        value: (device) => device.reporting_interval_seconds,
        cell: (device) => formatDuration(device.reporting_interval_seconds),
      },
      {
        id: "after",
        header: "Offline after",
        hideable: false,
        align: "end",
        mobile: "meta",
        value: (device) => device.offline_after_seconds,
        cell: (device) => formatDuration(device.offline_after_seconds),
      },
      {
        id: "suggested",
        header: "Suggested",
        hideable: false,
        align: "end",
        mobile: "meta",
        value: (device) => device.suggested_offline_after_seconds,
        cell: (device) => formatDuration(device.suggested_offline_after_seconds),
      },
    ],
    [org],
  )
  return (
    <Panel aria-labelledby="offline-too-short">
      <PanelHeader>
        <PanelTitle id="offline-too-short">Offline after is too short</PanelTitle>
        {action && <PanelActions>{action}</PanelActions>}
      </PanelHeader>
      <PanelContent className="flex flex-col gap-3">
        <p className="text-muted-foreground">
          {check.total === 1 ? "This device reports" : `These ${check.total.toLocaleString()} devices report`} less often than that, so an
          alert opens while {check.total === 1 ? "it works" : "they work"} normally.
        </p>
        <DataTable
          id="offline-too-short"
          label="Devices that report less often"
          noun={["device", "devices"]}
          rows={check.devices}
          rowKey={(device) => device.device_uuid}
          rowHref={(device) => `${devicePath(org, device.device_uuid)}/connectivity`}
          columns={columns}
          note={
            check.total > check.devices.length
              ? `Showing the ${check.devices.length.toLocaleString()} that report least often of ${check.total.toLocaleString()}.`
              : undefined
          }
        />
      </PanelContent>
    </Panel>
  )
}
