import { useEffect, useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import type {
  DashboardControlColumns,
  DeviceCommand,
  DeviceOverride,
  Measurement,
  OverrideDuration,
} from "@iot-os/api-client"
import { Alert, AlertDescription } from "@iot-os/ui/components/alert"
import { Button } from "@iot-os/ui/components/button"
import { DurationPicker } from "@iot-os/ui/components/duration-picker"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { Status } from "@iot-os/ui/components/status-mark"
import { api } from "../lib/api"
import { telemetryRequest } from "../dashboards/requests"
import { useDevices } from "../dashboards/panelData"
import { useUnsavedContribution } from "../lib/unsaved"
import { RequestError } from "../components/forms"
import { formatValue } from "../devices/shared"
import { stateLabel } from "../dashboards/profileDisplay"
import { ParameterControl } from "./ParameterControl"
import { durationLabel, overrideBy, overrideDurations, overrideState, overrideUntil } from "./overrides"
import { outOfAutomatic } from "../automation/device-state"
import {
  controlSpec,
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
export function DeviceControls({
  org,
  deviceUuid,
  allowed,
  preview = false,
  sources,
  columns,
}: {
  org: string
  deviceUuid: string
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
  return (
    <div className="flex flex-col gap-4">
      <RequestError error={query.error ?? deviceQuery?.error ?? overrides.error} />
      {overrides.isError && (
        <p role="status" className="text-meta text-warning">
          Which points are overridden could not be read. Sending waits until they can.
        </p>
      )}
      {(query.isPending || deviceQuery?.isPending) && (
        <p role="status">Loading controls…</p>
      )}
      {preview && (
        <p className="text-sm text-muted-foreground">
          Preview only. Controls are available after leaving dashboard editing.
        </p>
      )}
      {!preview && !ready && snapshot && !overridesUnknown && (
        <p role="status" className="text-sm text-muted-foreground">
          {!allowed
            ? "Your role can view device state. Sending requires command permission."
            : blocked
              ? `Controls cannot send. ${blocked}`
              : "Sending is unavailable. Waiting for an online device with fresh, compatible state."}
        </p>
      )}
      {!selected.length && snapshot && (
        <p>No writable state parameters are configured.</p>
      )}
      <div className="device-controls-container">
        <div className="device-controls-grid" data-columns={resolvedColumns}>
        {selected.map((source) => {
          const parameter = parameters.find(
            (p) => p.uuid === source.parameter_uuid,
          )
          if (!parameter)
            return (
              <p key={source.parameter_uuid}>
                {source.label ?? "Parameter"}: control unavailable in the
                applied configuration.
              </p>
            )
          const reading = snapshot?.latest.data.find(
            (r) => r.parameter_uuid === parameter.uuid,
          )
          const command = snapshot?.commands.find(
            (c) =>
              c.parameter_uuid === parameter.uuid &&
              c.configuration_uuid === device?.applied_configuration_uuid,
          )
          const pending = command && outstandingCommand(command.status)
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
          return (
            <div
              key={parameter.uuid + device?.applied_configuration_uuid}
              className="flex min-w-0 flex-col gap-2 rounded-box border p-3"
            >
              <ParameterControl
                parameter={{
                  ...parameter,
                  label: source.label || parameter.label,
                }}
                reported={reading?.value}
                pending={pending ? command.value : undefined}
                disabled={
                  !ready ||
                  !fresh ||
                  controlSpec(parameter).kind === "unsupported"
                }
                onCommit={async (value) => {
                  if (automaticFor(parameter.uuid)) {
                    setWaiting((current) => ({ ...current, [parameter.uuid]: value }))
                    return
                  }
                  await send(parameter.uuid, value)
                }}
                onDirty={(value) =>
                  setDirty((current) => ({
                    ...current,
                    [parameter.uuid]: value,
                  }))
                }
              />
              {overridePoint && !override && !overridesUnknown && (
                <div className="flex flex-col gap-1">
                  <label htmlFor={`override-for-${parameter.uuid}`} className="text-meta text-muted-foreground">
                    Take out of automatic for
                  </label>
                  <DurationPicker
                    id={`override-for-${parameter.uuid}`}
                    size="sm"
                    disabled={!ready || !fresh || Boolean(pending)}
                    value={durations[parameter.uuid] ?? device?.override_default_duration ?? "four_hours"}
                    onValueChange={(next) =>
                      setDurations((current) => ({ ...current, [parameter.uuid]: next as OverrideDuration }))
                    }
                    options={overrideDurations}
                  />
                </div>
              )}
              {override && (
                <div className="flex flex-col gap-1.5" data-override={overrideState(override)}>
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                    <Status value={overrideState(override)} domain="override" />
                    <span className="text-meta text-muted-foreground">
                      {override.made === "building" ? (
                        "Nobody of the platform did this. It stays until somebody puts it back."
                      ) : (
                        <>
                          By {overrideBy(override)} <RelativeTime at={override.started_at} never={null} /> ·{" "}
                          {override.release_at ? `until ${overrideUntil(override).replace(/^Was due /, "")}` : "until released"}
                        </>
                      )}
                    </span>
                  </div>
                  {override.release_failed_at && (
                    <p role="alert" className="text-sm text-destructive">
                      The release at the end of its time did not arrive. {override.release_failure} Nothing tries again
                      until somebody releases it.
                    </p>
                  )}
                  {override.can_release ? (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="self-start"
                      disabled={!ready || Boolean(pending) || releaseError === true}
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
                    <p role="alert" className="text-sm text-destructive">
                      {releaseError}
                    </p>
                  )}
                </div>
              )}
              {ready && !fresh && (
                <p role="status" className="text-sm text-warning">
                  Latest state is stale. Control unavailable.
                </p>
              )}
              {pending && command && (
                <p role="status" className="text-sm text-muted-foreground">
                  Applying {stateLabel(parameter, command.value, formatValue)}…
                </p>
              )}
              {Object.hasOwn(waiting, parameter.uuid) && (() => {
                const automatic = automaticFor(parameter.uuid)
                const value = waiting[parameter.uuid]
                const name = device?.name ?? "This equipment"
                const busy = sendingBoth[parameter.uuid] ?? false
                const duration = automatic ? durations[automatic.parameter.uuid] ?? device?.override_default_duration ?? "four_hours" : null
                return (
                  <Alert>
                    <AlertDescription>
                      <p>
                        {automatic
                          ? `${name} is in automatic (${automatic.parameter.label}), and may not follow ${source.label || parameter.label} until it is taken out of automatic.`
                          : `${name} is no longer in automatic.`}
                      </p>
                      <div className="mt-2 flex flex-wrap gap-2">
                        {automatic && duration && (
                          <Button type="button" size="sm" disabled={!ready || busy} onClick={() => void sendBoth(parameter.uuid, value)}>
                            Take out of automatic for {durationLabel(duration).toLowerCase()} and set {stateLabel(parameter, value, formatValue)}
                          </Button>
                        )}
                        <Button type="button" variant="outline" size="sm" disabled={!ready || busy} onClick={() => {
                          setWaiting(({ [parameter.uuid]: _sent, ...rest }) => rest)
                          void send(parameter.uuid, value).catch((reason) => setBothError((current) => ({ ...current, [parameter.uuid]: reason instanceof Error ? reason.message : "Could not send." })))
                        }}>
                          Set {stateLabel(parameter, value, formatValue)} only
                        </Button>
                        <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={() => setWaiting(({ [parameter.uuid]: _gone, ...rest }) => rest)}>
                          Cancel
                        </Button>
                      </div>
                    </AlertDescription>
                  </Alert>
                )
              })()}
              {bothError[parameter.uuid] && (
                <p role="alert" className="text-sm text-destructive">{bothError[parameter.uuid]}</p>
              )}
              {command && ["observed", "already_at_target"].includes(command.status) && (() => {
                // The setpoint is reached; the equipment may still be getting there (spec 040
                // edge case): the reading named after the setpoint, while it differs.
                const follows = parameter.key.endsWith("_setpoint")
                  ? snapshot?.latest.data.find((r) => r.key === parameter.key.slice(0, -"_setpoint".length))
                  : undefined
                const target = Number(command.value), now = Number(follows?.value)
                if (!follows || !Number.isFinite(target) || !Number.isFinite(now) || Math.abs(now - target) < 0.5) return null
                return (
                  <p role="status" className="text-sm text-muted-foreground">
                    {follows.label} is at {formatValue(now)}{follows.unit ? ` ${follows.unit}` : ""}, still moving to {formatValue(target)}{follows.unit ? ` ${follows.unit}` : ""}.
                  </p>
                )
              })()}
              {command &&
                ["failed", "timed_out", "uncertain"].includes(
                  command.status,
                ) && (
                  <p role="alert" className="text-sm text-destructive">
                    {command.origin === "override_release"
                      ? "The platform's release of this override did not arrive."
                      : command.status === "timed_out"
                        ? "Update timed out."
                        : command.status === "uncertain"
                          ? "Update could not be confirmed."
                          : "Update failed."}{" "}
                    {command.diagnostic}
                  </p>
                )}
              {command &&
                ["observed", "already_at_target"].includes(command.status) && (
                  <span className="sr-only" role="status" aria-live="polite">
                    {source.label || parameter.label} updated successfully.
                  </span>
                )}
            </div>
          )
        })}
        </div>
      </div>
    </div>
  )
}
