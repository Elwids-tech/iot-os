import { useState } from "react"
import { Link } from "react-router-dom"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import type { ConnectivitySource, DeviceConnectivity, DeviceDetail, OfflineAlert } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { Alert, AlertDescription, AlertTitle } from "@iot-os/ui/components/alert"
import { Status, StatusMark } from "@iot-os/ui/components/status-mark"
import { statusOf } from "@iot-os/ui/lib/status"
import { PropertyList } from "@iot-os/ui/templates/entity-page"
import { EditorSheet, errorMessage, RequestError, SaveBar } from "../components/forms"
import { connectionStyles, inheritedSettings, settingText } from "../connectivity/model"
import { MuteNotice } from "../connectivity/Mutes"
import { OfflineSettingsFields } from "../connectivity/OfflineSettingsFields"
import { useOfflineDraft } from "../connectivity/useOfflineDraft"
import { api } from "../lib/api"
import { useUnsaved } from "../lib/unsaved"
import { connectivityStatus, formatDuration, offlineAfterText, offlineReason } from "./model"
import { devicePath, deviceProfile, profilePath, Section } from "./shared"

const sources: Record<ConnectivitySource, string> = {
  default: "Platform default",
  automatic: "Automatic: 3 × reporting interval + poll interval, at least 15 min",
  adapter: "Data source",
  profile: "Profile",
  device: "This device",
}

function useConnectivity(org: string, device: DeviceDetail) {
  return useQuery({
    queryKey: ["device-connectivity", org, device.uuid, device.state_revision],
    queryFn: ({ signal }) => api.deviceConnectivity(org, device.uuid, signal),
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  })
}

/**
 * The one place a device page says it is offline: for how long and why, and how often it
 * usually reports, with the alert and how that is judged. The header says when it was last seen.
 */
export function OfflineNotice({
  org,
  device,
  alert,
  explained = false,
}: {
  org: string
  device: DeviceDetail
  alert: OfflineAlert
  /** The Offline detection panel is on this tab already. */
  explained?: boolean
}) {
  const state = useConnectivity(org, device).data?.state
  return (
    <Alert>
      <AlertTitle>
        <StatusMark tone="critical" className="whitespace-normal">
          <span className="min-w-0">
            Offline
            {alert.since && (
              <>
                {" "}for <RelativeTime at={alert.since} bare />
              </>
            )}
            {offlineReason(alert).replace(/^Offline/, "")}
          </span>
        </StatusMark>
      </AlertTitle>
      <AlertDescription className="flex flex-wrap gap-x-4 gap-y-1">
        {state?.reporting_interval_seconds != null && (
          <span>It usually reports about every {formatDuration(state.reporting_interval_seconds)}.</span>
        )}
        <Link to={`/organizations/${encodeURIComponent(org)}/alerts/${encodeURIComponent(alert.uuid)}`} className="tap-target">Open the alert</Link>
        {!explained && (
          <Link to={devicePath(org, device.uuid) + "/connectivity"} className="tap-target">Offline detection</Link>
        )}
      </AlertDescription>
    </Alert>
  )
}

/**
 * How offline detection sees the device (spec 018): its state, when it was last heard and
 * observed, how often it reports, and the settings in effect with where each came from.
 * A person who manages devices sets the device's own here.
 */
export function ConnectivitySection({ org, device, canManage }: { org: string; device: DeviceDetail; canManage: boolean }) {
  const [editing, setEditing] = useState(false)
  const connectivity = useConnectivity(org, device)
  const data = connectivity.data
  const state = data?.state
  const status = state ? connectivityStatus(state, device.diagnostic) : null
  const alertPath = (uuid: string) =>
    `/organizations/${encodeURIComponent(org)}/alerts/${encodeURIComponent(uuid)}`
  return (
    <Section
      title="Offline detection"
      meta={status ? <Status value={status} domain="connectivity" /> : undefined}
      actions={
        canManage &&
        data && (
          <Button size="sm" variant="outline" onClick={() => setEditing(true)}>
            Change settings
          </Button>
        )
      }
    >
      {connectivity.isPending ? (
        <Skeleton className="h-24 w-full" />
      ) : connectivity.error || !data || !state ? (
        <p className="text-sm text-muted-foreground">Offline detection could not be loaded.</p>
      ) : (
        <div className="flex flex-col gap-2 text-sm">
          {data.alert && (
            <p>
              <Link className="text-primary underline-offset-4 hover:underline" to={alertPath(data.alert.uuid)}>
                {offlineReason(data.alert)}
              </Link>
              {data.alert.since && (
                <span className="text-muted-foreground">
                  {" "}· since <RelativeTime at={data.alert.since} />
                </span>
              )}
            </p>
          )}
          {data.warning && <TooShort org={org} device={device} data={data} warning={data.warning} canManage={canManage} />}
          {state.state === "unknown" && (
            <p className="text-muted-foreground">
              The runtime could not be reached, so the detection state is unknown. The settings below still apply.
            </p>
          )}
          {state.state === "interrupted" && (
            <p className="text-muted-foreground">
              {state.interruption === "adapter"
                ? "Its adapter is not running. Silence while it is down does not count towards going offline."
                : "The platform lost its broker connection. Silence counts again once it reconnects."}
            </p>
          )}
          <PropertyList
            items={[
              { label: "Last heard", value: <RelativeTime at={state.last_heard_at} never="Not since monitoring started" /> },
              ...(state.last_observed_at
                ? [{ label: "Last observed", value: <RelativeTime at={state.last_observed_at} /> }]
                : []),
              {
                label: "Reporting interval",
                value:
                  state.reporting_interval_seconds !== null
                    ? `About ${formatDuration(state.reporting_interval_seconds)}`
                    : <span className="text-muted-foreground">Not known yet</span>,
              },
              {
                label: "Poll interval",
                value:
                  data.effective.poll_interval_seconds !== null
                    ? formatDuration(data.effective.poll_interval_seconds)
                    : <span className="text-muted-foreground">Not polled</span>,
              },
              { label: "Offline alerts", value: <Sourced value={settingText.enabled(data.effective.enabled)} source={data.inherited_from.enabled} /> },
              {
                label: "Offline after",
                value: (
                  <>
                    {offlineAfterText(state, data.effective.offline_after_seconds)}
                    <span className="block text-meta text-muted-foreground">
                      {sources[data.inherited_from.offline_after_seconds] ?? data.inherited_from.offline_after_seconds}
                    </span>
                  </>
                ),
              },
              { label: "Grace period", value: <Sourced value={formatDuration(data.effective.grace_seconds)} source={data.inherited_from.grace_seconds} /> },
              {
                label: "Connection",
                value: (
                  <>
                    {connectionStyles[data.effective.style] ?? data.effective.style}
                    <span className="block text-meta text-muted-foreground">
                      {data.style_locked ? "A data source feeds this device, so only silence counts" : sources[data.inherited_from.style]}
                    </span>
                  </>
                ),
              },
              { label: "Severity", value: <Sourced value={statusOf(data.effective.severity).label} source={data.inherited_from.severity} /> },
            ]}
          />
        </div>
      )}
      {editing && data && <EditSettings org={org} device={device} data={data} onClose={() => setEditing(false)} />}
    </Section>
  )
}

/** A setting in effect, and where it came from. */
function Sourced({ value, source }: { value: string; source: ConnectivitySource }) {
  return (
    <>
      {value}
      <span className="block text-meta text-muted-foreground">{sources[source] ?? source}</span>
    </>
  )
}

/** The device is called offline between two readings (FR-004a): says so, and offers the value that is not. */
function TooShort({
  org,
  device,
  data,
  warning,
  canManage,
}: {
  org: string
  device: DeviceDetail
  data: DeviceConnectivity
  warning: NonNullable<DeviceConnectivity["warning"]>
  canManage: boolean
}) {
  const cache = useQueryClient()
  const suggested = formatDuration(warning.suggested_offline_after_seconds)
  const use = useMutation({
    mutationFn: () =>
      api.saveDeviceConnectivity(org, device.uuid, {
        revision: data.revision,
        overrides: { ...data.overrides, offline_after_seconds: warning.suggested_offline_after_seconds },
      }),
    onSuccess: () => toast.success(`This device now counts as offline after ${suggested}.`),
    onError: (error) => toast.error(errorMessage(error)),
    onSettled: () => cache.invalidateQueries({ queryKey: ["device-connectivity", org, device.uuid] }),
  })
  return (
    <Alert>
      <AlertTitle>
        <StatusMark tone="warning" className="whitespace-normal">Offline after is too short</StatusMark>
      </AlertTitle>
      <AlertDescription className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <span className="min-w-0 flex-1 basis-64">
          It reports about every {formatDuration(warning.reporting_interval_seconds)} and counts as offline after{" "}
          {formatDuration(warning.offline_after_seconds)}, so an alert opens while it works normally.
        </span>
        {canManage && (
          <Button size="sm" variant="outline" className="text-foreground" disabled={use.isPending} onClick={() => use.mutate()}>
            {use.isPending ? "Saving…" : `Use ${suggested} for this device`}
          </Button>
        )}
      </AlertDescription>
    </Alert>
  )
}

/** The device's own settings; what it leaves alone follows its profile. */
function EditSettings({ org, device, data, onClose }: { org: string; device: DeviceDetail; data: DeviceConnectivity; onClose: () => void }) {
  const cache = useQueryClient()
  const profile = deviceProfile(device)
  const followed = useQuery({
    queryKey: ["profile-connectivity", org, profile?.uuid],
    queryFn: ({ signal }) => api.profileConnectivity(org, profile!.uuid, signal),
    enabled: Boolean(profile),
  })
  const own = (saved: DeviceConnectivity) => ({ revision: saved.revision, settings: saved.overrides })
  const refresh = () => cache.invalidateQueries({ queryKey: ["device-connectivity", org, device.uuid] })
  const form = useOfflineDraft(
    own(data),
    async ({ revision, settings }) => {
      const saved = own(await api.saveDeviceConnectivity(org, device.uuid, { revision, overrides: settings }))
      void refresh()
      return saved
    },
    async () => {
      void refresh()
      return own(await api.deviceConnectivity(org, device.uuid))
    },
  )
  useUnsaved(form.dirty)
  return (
    <EditorSheet
      title="Offline settings"
      description={`Settings for ${device.name} alone. They take effect when saved.`}
      dirty={form.dirty}
      busy={form.busy}
      onClose={onClose}
    >
      <form
        className="flex min-h-0 flex-1 flex-col"
        onSubmit={async (event) => {
          event.preventDefault()
          if (await form.submit()) {
            toast.success("Offline settings saved.")
            onClose()
          }
        }}
      >
        <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-6 py-5">
          {profile && (
            <p className="text-muted-foreground">
              What you leave as it is follows{" "}
              <Link className="underline underline-offset-4" to={`${profilePath(org, profile.uuid)}/offline-alerts`}>
                {profile.name}
              </Link>
              , also when that changes.
            </p>
          )}
          <OfflineSettingsFields
            draft={form.draft}
            onChange={form.setDraft}
            inherited={followed.data && inheritedSettings(followed.data.settings, followed.data.defaults)}
            from="Same as profile"
            errors={form.errors}
            styleLocked={Boolean(data.style_locked)}
            disabled={form.busy}
          />
          <RequestError error={form.error}>
            {form.stale && (
              <Button type="button" size="sm" variant="outline" className="mt-2" onClick={() => void form.reload()}>
                Load the saved settings
              </Button>
            )}
          </RequestError>
        </div>
        <SaveBar dirty={form.dirty} busy={form.busy} onCancel={onClose} label="Save settings" />
      </form>
    </EditorSheet>
  )
}

/** Says that the device's offline alerts are muted, by a mute of its own or of what it belongs to. */
export function DeviceMuteNotice({ org, device, canManage }: { org: string; device: DeviceDetail; canManage: boolean }) {
  const mute = useConnectivity(org, device).data?.mute
  return mute ? <MuteNotice org={org} mute={mute} here={{ type: "device", uuid: device.uuid }} canManage={canManage} /> : null
}
