import { Fragment, useEffect, useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import type {
  DashboardControlColumns,
  DeviceCommand,
  DeviceOverride,
  Measurement,
  OverrideDuration,
} from "@iot-os/api-client"
import { LockIcon } from "lucide-react"
import { Button } from "@iot-os/ui/components/button"
import { ControlNote, ControlTile, type ControlState } from "@iot-os/ui/components/control-tile"
import { DurationPicker } from "@iot-os/ui/components/duration-picker"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { Status } from "@iot-os/ui/components/status-mark"
import { api } from "../lib/api"
import { telemetryRequest } from "../dashboards/requests"
import { useDevices } from "../dashboards/panelData"
import { useUnsavedContribution } from "../lib/unsaved"
import { RequestError } from "../components/forms"
import { formatValue } from "../devices/shared"
import { ParameterControl, valueWords } from "./ParameterControl"
import { durationLabel, overrideBy, overrideDurations, overrideEnds, overrideState } from "./overrides"
import { outOfAutomatic } from "../automation/device-state"
import {
  outstandingCommand,
  writableParameters,
  type ControlValue,
} from "./model"
import { clientId } from "../lib/client-id"

type Snapshot = {
  commands: DeviceCommand[]
  latest: {
    data: Measurement[]
    presence: string
    configuration_uuid?: string
  }
}
const sending = new Set<string>()

/**
 * How a command ended without the device reporting the value. A command that timed out was
 * sent, and one that is uncertain may have arrived, so neither says the device refused it.
 */
function failure(command: DeviceCommand, words: React.ReactNode) {
  const about = command.diagnostic?.trim() || command.reason?.trim()
  if (command.origin === "override_release") return <>The platform's release of this override did not arrive. {about}</>
  if (command.status === "uncertain") return <>Setting to {words} could not be confirmed. It may still have reached the device.</>
  return <>Not set to {words}. {command.status === "timed_out" ? "The device did not confirm it in time." : about || "The command failed."}</>
}

export function DeviceControls({
  org,
  deviceUuid,
  title,
  allowed,
  preview = false,
  sources,
  columns,
}: {
  org: string
  deviceUuid: string
  /** The device's name, on a panel that does not say it elsewhere; its state stands beside it. */
  title?: string
  allowed: boolean
  preview?: boolean
  sources?: Array<{ parameter_uuid: string; label?: string }>
  columns?: DashboardControlColumns
}) {
  const cache = useQueryClient(),
    key = ["device-controls", org, deviceUuid]
  const [dirty, setDirty] = useState<Record<string, boolean>>({})
  // How long each override point is taken out of automatic for; the organization's default until changed.
  const [durations, setDurations] = useState<Record<string, OverrideDuration>>({})
  const [releasing, setReleasing] = useState<Record<string, string | boolean>>({})
  // A value set on equipment that is in automatic waits for the person to choose
  // (spec 040 US2 scenario 5): take it out of automatic and set it, or set it only.
  const [waiting, setWaiting] = useState<Record<string, ControlValue>>({})
  const [bothError, setBothError] = useState<Record<string, string>>({})
  const [sendingBoth, setSendingBoth] = useState<Record<string, boolean>>({})
  useUnsavedContribution(Object.values(dirty).some(Boolean))
  // Device metadata (profile, lifecycle, deployment) changes slowly and is
  // shared with dashboard panels; commands and reported state poll every
  // second. Each request takes its own slot in the shared queue.
  const deviceQuery = useDevices(org, [deviceUuid], 5000)(deviceUuid)
  const query = useQuery({
    queryKey: key,
    queryFn: async ({ signal }): Promise<Snapshot> => {
      const [commands, latest] = await Promise.all([
        telemetryRequest(signal, () =>
          api.deviceCommands(org, deviceUuid, signal),
        ),
        telemetryRequest(signal, () =>
          api.deviceLatest(org, deviceUuid, signal),
        ),
      ])
      return { commands, latest }
    },
    refetchInterval: 1000,
    refetchIntervalInBackground: false,
  })
  const snapshot = query.data,
    device = deviceQuery?.data
  useEffect(() => {
    setDirty({})
  }, [device?.applied_configuration_uuid])
  const parameters = writableParameters(device)
  // Command points that take equipment out of automatic (spec 040): what is overridden
  // now is read apart from the 1 s state, since it changes with commands, not readings.
  const overridePoints = device?.override_points ?? []
  const overrides = useQuery({
    queryKey: ["device-overrides", org, deviceUuid],
    queryFn: ({ signal }) => api.deviceOverrides(org, deviceUuid, signal),
    enabled: overridePoints.length > 0,
    refetchInterval: 5000,
    refetchIntervalInBackground: false,
  })
  // Unread, a point that is overridden looks like one that is not: nothing is offered or sent.
  const overridesUnknown = overridePoints.length > 0 && !overrides.isSuccess
  const selected =
    sources ??
    parameters.map((p) => ({ parameter_uuid: p.uuid, label: p.label }))
  const resolvedColumns = columns ?? (sources ? 1 : "auto")
  // Presence comes from the 1 s runtime read; the device record lags it.
  // A device collected from a building's server sends only where writing is on for
  // the platform, the organization and its connection (spec 040); the reason is the API's.
  const writes = device?.building_writes
  const blocked = writes && !writes.allowed ? writes.message : null
  const ready =
    allowed &&
    !blocked &&
    !preview &&
    !query.isError &&
    !deviceQuery?.isError &&
    !overridesUnknown &&
    device?.lifecycle === "active" &&
    ["applied", "failed"].includes(device.deployment_status) &&
    snapshot?.latest.presence === "online" &&
    snapshot?.latest.configuration_uuid === device.applied_configuration_uuid
  async function send(parameter: string, value: ControlValue) {
    const slot = `${org}:${deviceUuid}:${parameter}`
    if (sending.has(slot))
      throw new Error("A change for this parameter is already being sent.")
    if (!ready || !device?.applied_configuration_uuid)
      throw new Error("Wait for a fresh, online device state.")
    sending.add(slot)
    try {
      await cache.cancelQueries({ queryKey: key })
      const parameterKey = parameters.find((p) => p.uuid === parameter)?.key
      const point = overridePoints.find((p) => p.parameter_key === parameterKey)
      const command = await api.sendDeviceCommand(org, deviceUuid, {
        configuration_uuid: device.applied_configuration_uuid,
        parameter_uuid: parameter,
        value,
        idempotency_key: clientId(),
        // Anything but the automatic value takes the equipment out of automatic, for this long.
        ...(point && value !== point.automatic
          ? { override: { duration: durations[parameter] ?? device.override_default_duration ?? "four_hours" } }
          : {}),
      })
      cache.setQueryData<Snapshot>(key, (previous) =>
        previous
          ? {
              ...previous,
              commands: [
                command,
                ...previous.commands.filter((c) => c.uuid !== command.uuid),
              ],
            }
          : previous,
      )
      void cache.invalidateQueries({
        queryKey: ["device-commands", org, deviceUuid],
      })
    } finally {
      sending.delete(slot)
      void cache.invalidateQueries({ queryKey: key })
      void cache.invalidateQueries({ queryKey: ["device-overrides", org, deviceUuid] })
    }
  }
  /**
   * The override point that keeps this point's equipment in automatic now, if any: a
   * device with an override point at its automatic value and no override standing.
   * A setpoint such equipment may ignore until it is taken out of automatic.
   */
  function automaticFor(parameterUuid: string) {
    const parameter = parameters.find((p) => p.uuid === parameterUuid)
    if (!parameter || overridePoints.some((p) => p.parameter_key === parameter.key)) return null
    for (const point of overridePoints) {
      const modeParameter = parameters.find((p) => p.key === point.parameter_key)
      if (!modeParameter || overrides.data?.some((o) => o.parameter_uuid === modeParameter.uuid)) continue
      const now = snapshot?.latest.data.find((r) => r.parameter_uuid === modeParameter.uuid)?.value
      if (now === point.automatic) return { parameter: modeParameter, point }
    }
    return null
  }
  /** The override point's command, then the value: two commands, each in the log. */
  async function sendBoth(parameterUuid: string, value: ControlValue) {
    const automatic = automaticFor(parameterUuid)
    setBothError(({ [parameterUuid]: _gone, ...rest }) => rest)
    setSendingBoth((current) => ({ ...current, [parameterUuid]: true }))
    try {
      if (automatic) await send(automatic.parameter.uuid, outOfAutomatic({ ...automatic.parameter, override: { automatic: automatic.point.automatic } }) as ControlValue)
      await send(parameterUuid, value)
      setWaiting(({ [parameterUuid]: _sent, ...rest }) => rest)
    } catch (reason) {
      setBothError((current) => ({ ...current, [parameterUuid]: reason instanceof Error ? reason.message : "Could not send." }))
    } finally {
      setSendingBoth((current) => ({ ...current, [parameterUuid]: false }))
    }
  }
  async function release(override: DeviceOverride) {
    setReleasing((current) => ({ ...current, [override.parameter_uuid]: true }))
    try {
      await api.releaseOverride(org, deviceUuid, override.parameter_uuid)
      setReleasing((current) => ({ ...current, [override.parameter_uuid]: false }))
    } catch (reason) {
      setReleasing((current) => ({
        ...current,
        [override.parameter_uuid]: reason instanceof Error ? reason.message : "Could not release this override.",
      }))
    } finally {
      void cache.invalidateQueries({ queryKey: key })
      void cache.invalidateQueries({ queryKey: ["device-overrides", org, deviceUuid] })
      void cache.invalidateQueries({ queryKey: ["device-commands", org, deviceUuid] })
    }
  }
  const presence = snapshot?.latest.presence
  const away = Boolean(presence) && presence !== "online"
  const reported = snapshot?.latest.data.reduce<string | null>(
    (last, reading) => (!last || reading.received_at > last ? reading.received_at : last),
    null,
  )
  // Said once for the device, not in every control.
  const line = preview ? (
    "Preview only. Controls work once the dashboard is saved and out of editing."
  ) : !snapshot || !device ? null : !allowed ? (
    <span className="inline-flex items-start gap-1">
      <LockIcon aria-hidden className="mt-0.5 size-3 shrink-0" />
      View only. You need permission to send commands.
    </span>
  ) : blocked ? (
    `Nothing can be sent. ${blocked}`
  ) : away ? (
    <>
      {reported && <>Last reported <RelativeTime at={reported} />. </>}
      Nothing can be sent until {title ? "it" : "the device"} is back.
    </>
  ) : device.lifecycle !== "active" ? (
    "Nothing can be sent while the device is not active."
  ) : !ready && !query.isError && !deviceQuery?.isError && !overridesUnknown ? (
    "Nothing can be sent until the device runs its current configuration."
  ) : null
  return (
    <div className="flex flex-col gap-2">
      <RequestError error={query.error ?? deviceQuery?.error ?? overrides.error} />
      {(title || line) && (
        <div className="flex flex-wrap items-start gap-x-2 gap-y-0.5 text-meta text-muted-foreground">
          {title && <h3>{title}</h3>}
          {title && away && !preview && <Status value={presence} className="text-foreground" />}
          {line && <p role="status">{line}</p>}
        </div>
      )}
      {overrides.isError && (
        <ControlNote tone="warning" className="mt-0">
          Which points are overridden could not be read. Sending waits until they can.
        </ControlNote>
      )}
      {(query.isPending || deviceQuery?.isPending) && (
        <div role="status" className="device-controls-container">
          <span className="sr-only">Loading controls…</span>
          <div className="device-controls-grid" data-columns={resolvedColumns}>
            {(sources ?? [1, 2, 3, 4]).slice(0, 8).map((_, at) => (
              <Skeleton key={at} className="h-[4.75rem] rounded-[calc(var(--widget-radius)*0.6)]" />
            ))}
          </div>
        </div>
      )}
      {!selected.length && snapshot && device && (
        <p className="text-sm text-muted-foreground">The device's configuration has nothing that can be set.</p>
      )}
      {snapshot && device && (
      <div className="device-controls-container">
        <div className="device-controls-grid relative" data-columns={resolvedColumns}>
        {selected.map((source) => {
          const found = parameters.find((p) => p.uuid === source.parameter_uuid)
          if (!found)
            return (
              <ControlTile
                key={source.parameter_uuid}
                name={source.label ?? "Parameter"}
                note={<ControlNote className="mt-0">Not in the device's applied configuration</ControlNote>}
              />
            )
          const parameter = { ...found, label: source.label || found.label }
          const set = (value: ControlValue) => valueWords(parameter, value)
          const reading = snapshot.latest.data.find((r) => r.parameter_uuid === parameter.uuid)
          const command = snapshot.commands.find(
            (c) => c.parameter_uuid === parameter.uuid && c.configuration_uuid === device.applied_configuration_uuid,
          )
          const pending = Boolean(command && outstandingCommand(command.status))
          const overridePoint = overridePoints.find((p) => p.parameter_key === parameter.key)
          const override = overrides.data?.find((o) => o.parameter_uuid === parameter.uuid)
          const releaseError = releasing[parameter.uuid]
          const fresh =
            reading?.quality === "good" &&
            !reading.historical &&
            Date.now() - Date.parse(reading.received_at) <
              // A point collected from a building's server is reported once every
              // rhythm while it is steady, so its state stays current that long.
              (writes?.state_within_seconds ??
                Math.min(
                  30,
                  typeof parameter.reporting?.stale_after_seconds === "number"
                    ? parameter.reporting.stale_after_seconds
                    : 30,
                )) *
                1000
          const none = reading?.value === null || reading?.value === undefined
          const state: ControlState = preview
            ? "waiting"
            : !allowed
              ? "view"
              : !ready
                ? "off"
                : pending
                  ? "waiting"
                  : !fresh
                    ? "off"
                    : "ready"
          const failed =
            command &&
            ["failed", "timed_out", "uncertain"].includes(command.status) &&
            // The device got there after all, late or by hand: nothing is left to say.
            (command.origin === "override_release" || none || reading.value !== command.value)
          // The setpoint is reached; the equipment may still be getting there (spec 040
          // edge case): the reading named after the setpoint, while it differs.
          const follows =
            command && ["observed", "already_at_target"].includes(command.status) && parameter.key.endsWith("_setpoint")
              ? snapshot.latest.data.find((r) => r.key === parameter.key.slice(0, -"_setpoint".length))
              : undefined
          const going = Number(command?.value), now = Number(follows?.value)
          const moving = follows && Number.isFinite(going) && Number.isFinite(now) && Math.abs(now - going) >= 0.5
          const unit = follows?.unit ? ` ${follows.unit}` : ""
          const notes = [
            pending && (
              <ControlNote key="waiting" tone="waiting">
                Setting to {set(command!.value as ControlValue)}…
              </ControlNote>
            ),
            failed && (
              <ControlNote key="failed" tone="failed">
                {failure(command, set(command.value as ControlValue))}{" "}
                <RelativeTime at={command.completed_at ?? command.created_at} className="whitespace-nowrap text-muted-foreground" />
              </ControlNote>
            ),
            none ? (
              <ControlNote key="none">No reading yet</ControlNote>
            ) : (
              ready && !fresh && !pending && (
                <ControlNote key="late">
                  Last reported <RelativeTime at={reading.received_at} />. Waiting for a new reading.
                </ControlNote>
              )
            ),
            moving && (
              <ControlNote key="moving" role="status">
                {follows.label} is at {formatValue(now)}{unit}, still moving to {formatValue(going)}{unit}.
              </ControlNote>
            ),
          ].filter(Boolean)
          const question = Object.hasOwn(waiting, parameter.uuid)
          const more = [
            overridePoint && !override && !overridesUnknown && allowed && (
              <div key="for" className="flex flex-col gap-1">
                <label htmlFor={`override-for-${parameter.uuid}`} className="text-meta text-muted-foreground">
                  Take out of automatic for
                </label>
                <DurationPicker
                  id={`override-for-${parameter.uuid}`}
                  size="sm"
                  className="max-w-full min-w-0"
                  disabled={!ready || !fresh || pending}
                  value={durations[parameter.uuid] ?? device.override_default_duration ?? "four_hours"}
                  onValueChange={(next) =>
                    setDurations((current) => ({ ...current, [parameter.uuid]: next as OverrideDuration }))
                  }
                  options={overrideDurations}
                />
              </div>
            ),
            override && (
              <div key="override" className="flex flex-col gap-1.5" data-override={overrideState(override)}>
                <div className="flex flex-wrap items-start gap-x-2 gap-y-0.5 text-meta">
                  <Status value={overrideState(override)} domain="override" />
                  <span className="text-muted-foreground">
                    {override.made === "building" ? (
                      "Nobody of the platform did this. It stays until somebody puts it back."
                    ) : (
                      <>
                        By {overrideBy(override)} <RelativeTime at={override.started_at} never={null} /> ·{" "}
                        {overrideEnds(override)}
                      </>
                    )}
                  </span>
                </div>
                {override.release_failed_at && (
                  <ControlNote tone="failed" className="mt-0">
                    The release at the end of its time did not arrive. {override.release_failure} Nothing tries again
                    until somebody releases it.
                  </ControlNote>
                )}
                {override.can_release ? (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    className="self-start"
                    disabled={!ready || pending || releaseError === true}
                    onClick={() => void release(override)}
                  >
                    Release to automatic
                  </Button>
                ) : (
                  allowed && (
                    <p className="text-meta text-muted-foreground">
                      Releasing an override somebody else made needs its own permission.
                    </p>
                  )
                )}
                {typeof releaseError === "string" && (
                  <ControlNote tone="failed" className="mt-0">
                    {releaseError}
                  </ControlNote>
                )}
              </div>
            ),
            question && (
              <AutomaticQuestion
                key="question"
                equipment={device.name}
                mode={automaticFor(parameter.uuid)?.parameter.label}
                name={parameter.label}
                value={set(waiting[parameter.uuid])}
                duration={(() => {
                  const mode = automaticFor(parameter.uuid)?.parameter.uuid
                  return mode ? durations[mode] ?? device.override_default_duration ?? "four_hours" : undefined
                })()}
                disabled={!ready}
                busy={sendingBoth[parameter.uuid] ?? false}
                onBoth={() => void sendBoth(parameter.uuid, waiting[parameter.uuid])}
                onOnly={() => {
                  const value = waiting[parameter.uuid]
                  setWaiting(({ [parameter.uuid]: _sent, ...rest }) => rest)
                  void send(parameter.uuid, value).catch((reason) => setBothError((current) => ({ ...current, [parameter.uuid]: reason instanceof Error ? reason.message : "Could not send." })))
                }}
                onCancel={() => setWaiting(({ [parameter.uuid]: _gone, ...rest }) => rest)}
              />
            ),
            bothError[parameter.uuid] && (
              <ControlNote key="error" tone="failed" className="mt-0">
                {bothError[parameter.uuid]}
              </ControlNote>
            ),
          ].filter(Boolean)
          return (
            <Fragment key={parameter.uuid + device.applied_configuration_uuid}>
              <ParameterControl
                parameter={parameter}
                value={none ? null : reading.value}
                target={pending ? (command!.value as ControlValue) : undefined}
                state={state}
                note={notes.length ? notes : undefined}
                onSend={async (value) => {
                  if (automaticFor(parameter.uuid)) {
                    setWaiting((current) => ({ ...current, [parameter.uuid]: value }))
                    return
                  }
                  await send(parameter.uuid, value)
                }}
                onDirty={(value) => setDirty((current) => ({ ...current, [parameter.uuid]: value }))}
              >
                {more.length ? more : undefined}
              </ParameterControl>
              {command && ["observed", "already_at_target"].includes(command.status) && (
                <span className="sr-only" role="status" aria-live="polite">
                  {parameter.label} updated successfully.
                </span>
              )}
            </Fragment>
          )
        })}
        </div>
      </div>
      )}
    </div>
  )
}

/**
 * Equipment in automatic may ignore a value (spec 040 US2 scenario 5), so nothing is sent
 * until the person chooses: out of automatic first, or the value on its own.
 */
function AutomaticQuestion({
  equipment,
  mode,
  name,
  value,
  duration,
  disabled,
  busy,
  onBoth,
  onOnly,
  onCancel,
}: {
  equipment: string
  /** The point that keeps it in automatic; none once somebody took it out. */
  mode?: string
  name: string
  value: React.ReactNode
  duration?: OverrideDuration
  disabled: boolean
  /** Its two commands are on their way: a second press would send them again. */
  busy: boolean
  onBoth: () => void
  onOnly: () => void
  onCancel: () => void
}) {
  // The names are sentences: they wrap inside a narrow tile instead of running out of it.
  const wrap = "h-auto min-h-7 max-w-full py-1 text-left whitespace-normal max-md:min-h-9"
  return (
    <div role="alert" className="flex flex-col items-start gap-2">
      <p className="text-meta">
        {mode
          ? `${equipment} is in automatic (${mode}), and may not follow ${name} until it is taken out of automatic.`
          : `${equipment} is no longer in automatic.`}
      </p>
      {mode && duration && (
        <Button type="button" size="sm" className={wrap} disabled={disabled || busy} onClick={onBoth}>
          <span>Take out of automatic for {durationLabel(duration).toLowerCase()} and set {value}</span>
        </Button>
      )}
      <div className="flex flex-wrap gap-1">
        <Button type="button" variant="outline" size="sm" className={wrap} disabled={disabled || busy} onClick={onOnly}>
          <span>Set {value} only</span>
        </Button>
        <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </div>
  )
}
