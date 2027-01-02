import { Status } from "@iot-os/ui/components/status-mark"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { formatDateTime } from "@iot-os/ui/lib/format"
import { useRef, useState, type ReactNode } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import {
  configurationProfile,
  type DeviceCommand,
  type DeviceDetail,
  type DeviceProfileParameter,
} from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { FieldGroup } from "@iot-os/ui/components/field"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@iot-os/ui/components/table"
import {
  Alert,
  AlertTitle,
  AlertDescription,
} from "@iot-os/ui/components/alert"
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile"
import { api } from "../lib/api"
import { useUnsaved } from "../lib/unsaved"
import { Choice, RequestError, Confirm } from "../components/forms"
import { controlSpec, parseControlValue } from "../controls/model"
import { ParameterControl } from "../controls/ParameterControl"
import {
  DeviceEmpty,
  formatValue,
  Section,
} from "./shared"
import type { DeviceOperation } from "./DeviceWorkspace"
import { clock } from "../alerts/shared"
import { clientId } from "../lib/client-id"

const outstanding = (c: DeviceCommand) =>
  ["prepared", "pending", "sent"].includes(c.status)
/** Why the text is not a value of the parameter; nothing while there is none yet. */
function problem(parameter: DeviceProfileParameter, text: string) {
  // A list of choices without its values: the server is the judge of what is typed.
  if (!text || controlSpec(parameter).kind === "unsupported") return ""
  try {
    parseControlValue(parameter, text)
    return ""
  } catch (reason) {
    return (reason as Error).message
  }
}

/** Who asked: the platform releases an override whose time ended for the person who made it. */
const askedBy = (c: DeviceCommand) =>
  c.origin === "override_release" ? `The platform, for ${c.actor_name}` : c.application ? `${c.actor_name} through ${c.application.name}` : c.actor_name

/** One command of the history at phone width: what it set, how that went, and by whom. */
function PhoneCommand({ command: c, device, children }: { command: DeviceCommand; device: DeviceDetail; children: ReactNode }) {
  const configuration = device.configurations.find((one) => one.uuid === c.configuration_uuid)
  const parameter = configuration && configurationProfile(configuration).parameters.find((p) => p.uuid === c.parameter_uuid)
  const words = (value: unknown) => `${formatValue(value)}${parameter?.unit ? ` ${parameter.unit}` : ""}`
  return (
    <li className="flex flex-col gap-0.5 py-3">
      <div className="flex flex-wrap items-baseline justify-between gap-x-3">
        <span className="min-w-0 font-medium break-words">
          {parameter?.label ?? c.parameter_uuid} to {words(c.value)}
        </span>
        <RelativeTime at={c.created_at} className="text-meta text-muted-foreground" />
      </div>
      <p className="flex flex-wrap items-center gap-x-3">
        <Status value={c.status} />
        <span className="text-muted-foreground">{askedBy(c)}</span>
      </p>
      {c.diagnostic && <p className="text-muted-foreground">{c.diagnostic}</p>}
      <p className="text-meta text-muted-foreground">
        {[
          c.previous_value !== null && c.previous_value !== undefined && `Was ${words(c.previous_value)}`,
          c.origin === "override_release" && "Released an override whose time ended",
          c.override_duration && `Override ${c.override_release_at ? `until ${formatDateTime(c.override_release_at)}` : "until released"}`,
          c.confirmed_at && `Confirmed ${clock(c.confirmed_at)}`,
          c.completed_at && `Completed ${clock(c.completed_at)}`,
          `Configuration ${configuration?.revision ?? "historical"}`,
        ]
          .filter(Boolean)
          .join(" · ")}
      </p>
      {children}
    </li>
  )
}

export function CommandsSection({
  org,
  device,
  allowed,
  run,
  busy,
}: {
  org: string
  device: DeviceDetail
  allowed: boolean
  run: DeviceOperation
  busy: boolean
}) {
  const phone = useIsMobile()
  const cache = useQueryClient(),
    [parameterUuid, setParameter] = useState(""),
    [value, setValue] = useState(""),
    [error, setError] = useState<unknown>(null),
    [review, setReview] = useState<DeviceCommand | null>(null),
    [cancel, setCancel] = useState<DeviceCommand | null>(null)
  const request = useRef<{ signature: string; key: string } | null>(null)
  const configuration = device.configurations.find(
    (c) => c.uuid === device.applied_configuration_uuid,
  )
  const parameters = configuration
    ? configurationProfile(configuration).parameters.filter(
        (p) =>
          p.accepts_command &&
          p.reports_state &&
          configuration.definition.mappings.some(
            (m) => m.parameter_uuid === p.uuid && m.command_metric,
          ),
      )
    : []
  const parameter = parameters.find((p) => p.uuid === parameterUuid)
  const key = ["device-commands", org, device.uuid]
  const query = useQuery({
    queryKey: key,
    queryFn: () => api.deviceCommands(org, device.uuid),
    refetchInterval: (q) =>
      q.state.data?.some((c) => ["pending", "sent"].includes(c.status))
        ? 1000
        : 5000,
    refetchIntervalInBackground: false,
  })
  useUnsaved(Boolean(value) || Boolean(review && review.status === "prepared"))
  // A device collected from a building's server (spec 040): the API says why it cannot send.
  const blocked =
    device.building_writes && !device.building_writes.allowed
      ? device.building_writes.message
      : null
  const ready =
    allowed &&
    !blocked &&
    device.lifecycle === "active" &&
    ["applied", "failed"].includes(device.deployment_status) &&
    device.presence === "online"
  async function remember(command: DeviceCommand) {
    cache.setQueryData<DeviceCommand[]>(key, (previous) => [
      command,
      ...(previous ?? []).filter((c) => c.uuid !== command.uuid),
    ])
    return command
  }
  return (
    <div className="flex flex-col gap-8">
      <RequestError error={error ?? query.error} />
      <Section title="Set device state">
        <div className="flex flex-col gap-5">
          {!parameters.length ? (
            <DeviceEmpty
              title="No controls configured"
              description="The applied configuration needs a writable parameter with an approved outbound mapping."
            />
          ) : (
            <>
              {!ready && (
                <Alert>
                  <AlertTitle>Controls are unavailable</AlertTitle>
                  <AlertDescription>
                    {!allowed
                      ? "Your role can view command history."
                      : (blocked ??
                        "The device must be online with a fully applied, compatible configuration.")}
                  </AlertDescription>
                </Alert>
              )}
              <form
                className="flex flex-col gap-5"
                onSubmit={async (e) => {
                  e.preventDefault()
                  if (!parameter || !configuration) return
                  setError(null)
                  try {
                    const proposed =
                        controlSpec(parameter).kind === "unsupported" ? value : parseControlValue(parameter, value),
                      signature = JSON.stringify([
                        configuration.uuid,
                        parameter.uuid,
                        proposed,
                      ])
                    if (request.current?.signature !== signature)
                      request.current = { signature, key: clientId() }
                    const command = await run(() =>
                      api.prepareDeviceCommand(org, device.uuid, {
                        configuration_uuid: configuration.uuid,
                        parameter_uuid: parameter.uuid,
                        value: proposed,
                        idempotency_key: request.current!.key,
                      }),
                    )
                    // The key is for asking again when no answer came. Kept longer, it would bring
                    // back this same request, even after it expired.
                    request.current = null
                    await remember(command)
                    setReview(command)
                  } catch (reason) {
                    setError(reason)
                  }
                }}
              >
                <FieldGroup className="grid items-start gap-4 sm:grid-cols-2">
                  <Choice
                    label="Control parameter"
                    value={parameterUuid}
                    onChange={(v) => {
                      setParameter(v)
                      setValue(
                        parameters.find((p) => p.uuid === v)?.data_type ===
                          "boolean"
                          ? "false"
                          : "",
                      )
                    }}
                    disabled={!ready || busy}
                    options={[
                      { value: "", label: "Choose a parameter" },
                      ...parameters.map((p) => ({
                        value: p.uuid,
                        label: p.label,
                      })),
                    ]}
                  />
                  {parameter && (
                    <ParameterControl
                      key={parameter.uuid}
                      parameter={parameter}
                      name="Proposed value"
                      value={value === "" ? null : value}
                      state={ready && !busy ? "ready" : "off"}
                      error={problem(parameter, value)}
                      onEdit={(next) => setValue(String(next))}
                    />
                  )}
                </FieldGroup>
                <div>
                  <Button
                    disabled={
                      !ready ||
                      !parameter ||
                      !value ||
                      Boolean(problem(parameter, value)) ||
                      busy ||
                      query.data?.some(
                        (c) =>
                          c.parameter_uuid === parameterUuid && outstanding(c),
                      )
                    }
                  >
                    Prepare command
                  </Button>
                </div>
              </form>
            </>
          )}
        </div>
      </Section>
      <Section
        title="Command history"
        meta="One outstanding request per parameter. Uncertain delivery is never retried."
      >
          {query.isPending ? (
            <p role="status">Loading commands…</p>
          ) : !query.data?.length ? (
            <DeviceEmpty
              title="No commands yet"
              description="Prepared requests, confirmations, and outcomes will appear here."
            />
          ) : phone ? (
            <ul aria-label="Command history" className="-my-2 divide-y">
              {query.data.map((c) => (
                <PhoneCommand key={c.uuid} command={c} device={device}>
                  {allowed && c.status === "prepared" && (
                    <div className="flex flex-wrap gap-2 pt-2">
                      <Button variant="outline" size="sm" disabled={busy || !ready} onClick={() => setReview(c)}>
                        Review
                      </Button>
                      <Button variant="ghost" size="sm" disabled={busy} onClick={() => setCancel(c)}>
                        Cancel request
                      </Button>
                    </div>
                  )}
                </PhoneCommand>
              ))}
            </ul>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Prepared</TableHead>
                  <TableHead>Parameter / value</TableHead>
                  <TableHead>Outcome</TableHead>
                  <TableHead>Confirmed / completed</TableHead>
                  <TableHead>Action</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {query.data.map((c) => {
                  const config = device.configurations.find(
                      (config) => config.uuid === c.configuration_uuid,
                    ),
                    p =
                      config &&
                      configurationProfile(config).parameters.find(
                        (p) => p.uuid === c.parameter_uuid,
                      )
                  return (
                    <TableRow key={c.uuid}>
                      <TableCell>
                        <RelativeTime at={c.created_at} />
                        <p className="text-xs text-muted-foreground">
                          {askedBy(c)}
                        </p>
                        <p className="text-xs text-muted-foreground">
                          Configuration {config?.revision ?? "historical"}
                        </p>
                      </TableCell>
                      <TableCell>
                        {p?.label ?? c.parameter_uuid}
                        <p className="font-mono">
                          {formatValue(c.value)} {p?.unit}
                        </p>
                        {c.previous_value !== null && c.previous_value !== undefined && (
                          <p className="text-xs text-muted-foreground">
                            Was {formatValue(c.previous_value)} {p?.unit}
                          </p>
                        )}
                        {c.origin === "override_release" && (
                          <p className="text-xs text-muted-foreground">Released an override whose time ended</p>
                        )}
                        {c.override_duration && (
                          <p className="text-xs text-muted-foreground">
                            Override{" "}
                            {c.override_release_at ? `until ${formatDateTime(c.override_release_at)}` : "until released"}
                          </p>
                        )}
                      </TableCell>
                      <TableCell>
                        <Status value={c.status} />
                        {c.diagnostic && (
                          <p className="max-w-md text-xs whitespace-normal text-muted-foreground">
                            {c.diagnostic}
                          </p>
                        )}
                      </TableCell>
                      <TableCell>
                        <RelativeTime at={c.confirmed_at} never="Not confirmed" />
                        <p className="text-xs text-muted-foreground">
                          <RelativeTime at={c.completed_at} never="Not completed" />
                        </p>
                      </TableCell>
                      <TableCell>
                        {allowed && c.status === "prepared" && (
                          <div className="flex gap-2">
                            <Button
                              variant="outline"
                              size="sm"
                              disabled={busy || !ready}
                              onClick={() => setReview(c)}
                            >
                              Review
                            </Button>
                            <Button
                              variant="ghost"
                              size="sm"
                              disabled={busy}
                              onClick={() => setCancel(c)}
                            >
                              Cancel request
                            </Button>
                          </div>
                        )}
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          )}
      </Section>
      <Confirm
        open={Boolean(review)}
        title="Confirm device state change?"
        description={`${device.name} (${device.code}) · ${parameters.find((p) => p.uuid === review?.parameter_uuid)?.label ?? "parameter"}: set to ${formatValue(review?.value)}. The request has a 30-second execution deadline. A matching cached value does not establish completion.`}
        action="Confirm and send"
        destructive={false}
        onClose={() => setReview(null)}
        onConfirm={async () => {
          if (!review) return
          await remember(
            await run(() =>
              api.confirmDeviceCommand(org, device.uuid, review.uuid),
            ),
          )
          request.current = null
          setValue("")
        }}
      />
      <Confirm
        open={Boolean(cancel)}
        title="Cancel this request?"
        description="The prepared command is withdrawn and never sent. You can prepare a new one afterwards."
        action="Cancel request"
        destructive={false}
        onClose={() => setCancel(null)}
        onConfirm={async () => {
          if (!cancel) return
          await remember(
            await run(() => api.cancelDeviceCommand(org, device.uuid, cancel.uuid)),
          )
          request.current = null
          setValue("")
        }}
      />
    </div>
  )
}
