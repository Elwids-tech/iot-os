import { useEffect, useRef, useState, type ReactNode } from "react"
import type {
  DeviceCandidate,
  DeviceMapping,
  DeviceProfileParameter,
  SparkplugMetric,
} from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { FieldDescription, FieldError } from "@iot-os/ui/components/field"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { Input } from "@iot-os/ui/components/input"
import { SearchableSelect } from "@iot-os/ui/components/searchable-select"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@iot-os/ui/components/table"
import { useWide } from "@iot-os/ui/hooks/use-wide"
import { cn } from "@iot-os/ui/lib/utils"
import { ArrowRightIcon, PencilIcon } from "lucide-react"
import { Choice } from "../components/forms"
import { conversionEligible, IncomingConversionFields } from "../profiles/IncomingConversionFields"
import {
  activeConversion,
  conversionShort,
  mappingGroup,
  metricFits,
  type DraftProblems,
  type MappingGroup,
} from "./mapping"
import { formatReading, Section } from "./shared"

/** Rows drawn at once; search reaches the rest. */
const SHOWN = 100
/** Names listed of what the source sends and nothing saves, before "and n more". */
const NAMED = 6

const groups: Array<[MappingGroup, string]> = [
  ["attention", "Needs attention"],
  ["own", "Set for this device"],
  ["matched", "Matched by name"],
  ["absent", "Not sent by this device yet"],
]

const sampleOf = (metric: SparkplugMetric | undefined) =>
  !metric || metric.is_null || metric.value === null || metric.value === undefined ? null : metric.value

const text = (value: unknown, unit?: string | null) => {
  const shown = formatReading(value)
  return (shown.length > 40 ? shown.slice(0, 40) + "…" : shown) + (unit ? ` ${unit}` : "")
}

/**
 * What the device sends and what it is saved as, a row for each of the profile's readings.
 * It is read first: only the row someone opens holds fields.
 */
export function ConfigurationReadings({
  parameters,
  mapped,
  matches,
  candidate,
  required,
  problems,
  open,
  onOpen,
  writable,
  busy,
  onChange,
  actions,
  step,
}: {
  parameters: DeviceProfileParameter[]
  mapped: Map<string, DeviceMapping>
  matches: Map<string, DeviceMapping>
  candidate: DeviceCandidate | undefined
  /** Whether this reading must be connected before the configuration can be applied. */
  required: (parameter: DeviceProfileParameter) => boolean
  problems: DraftProblems["rows"]
  open: string | null
  onOpen: (parameterUuid: string | null) => void
  writable: boolean
  busy: boolean
  /** Null disconnects the reading. */
  onChange: (parameterUuid: string, mapping: DeviceMapping | null) => void
  actions?: ReactNode
  /** The step's number while the device is being set up. */
  step?: ReactNode
}) {
  const [search, setSearch] = useState("")
  const metrics = candidate?.metrics
  const groupOf = (p: DeviceProfileParameter) =>
    mappingGroup({
      parameter: p,
      mapping: mapped.get(p.uuid),
      match: matches.get(p.uuid),
      metrics,
      required: required(p),
      problem: Boolean(problems[p.uuid]),
    })
  // The open row stays where it was opened: moving it on a change would take the fields, and
  // the focus in them, away from the person using them.
  const [held, setHeld] = useState<{ uuid: string; group: MappingGroup } | null>(null)
  const open_ = parameters.find((p) => p.uuid === open)
  if (open_ && held?.uuid !== open_.uuid) setHeld({ uuid: open_.uuid, group: groupOf(open_) })
  else if (!open_ && held) setHeld(null)

  const words = search.trim().toLowerCase()
  const found = parameters.filter((p) =>
    [p.label, p.key, mapped.get(p.uuid)?.metric ?? ""].join(" ").toLowerCase().includes(words),
  )
  const grouped = groups.map(([group, label]) => ({
    group,
    label,
    rows: found.filter((p) => (held?.uuid === p.uuid ? held.group : groupOf(p)) === group),
  }))
  let left = SHOWN
  const drawn = grouped.map((entry) => {
    const rows = entry.rows.slice(0, Math.max(0, left))
    left -= rows.length
    return { ...entry, drawn: rows }
  })
  const commands = parameters.some((p) => p.accepts_command)
  const columns = 3 + (commands ? 1 : 0) + (writable ? 1 : 0)
  const connected = parameters.filter((p) => mapped.has(p.uuid)).length
  const used = new Set([...mapped.values()].flatMap((m) => [m.metric, m.command_metric]))
  const unused = (metrics ?? []).filter((m) => !used.has(m.name))
  const sampled = (metrics ?? []).reduce<string | undefined>(
    (latest, m) => (m.timestamp && (!latest || m.timestamp > latest) ? m.timestamp : latest),
    undefined,
  )

  return (
    <Section
      title={<>{step}Readings</>}
      meta={`${connected} of ${parameters.length} connected`}
      actions={
        <>
          {parameters.length > 8 && (
            <Input
              aria-label="Find a reading or metric"
              placeholder="Find a reading or metric"
              className="h-8 w-52"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          )}
          {actions}
        </>
      }
    >
      <Table className="xl:table-fixed [&_tr>*:first-child]:pl-4 [&_tr>*:last-child]:pr-4">
        <TableHeader>
          <TableRow>
            <TableHead className="whitespace-normal max-md:w-1/2 md:w-2/5 xl:w-[36%]">The device sends</TableHead>
            <TableHead className="w-0 max-md:hidden xl:w-10">
              <span className="sr-only">is saved as</span>
            </TableHead>
            <TableHead className="whitespace-normal">Saved as</TableHead>
            {commands && <TableHead className="max-md:hidden md:w-36 xl:w-64">Commands</TableHead>}
            {writable && (
              <TableHead className="w-0 xl:w-20">
                <span className="sr-only">Actions</span>
              </TableHead>
            )}
          </TableRow>
        </TableHeader>
        {drawn.map(({ group, label, rows, drawn }) =>
          drawn.length ? (
            <TableBody key={group} className="not-first-of-type:border-t">
              <TableRow className="hover:bg-transparent">
                <TableHead scope="rowgroup" colSpan={columns} className="h-8 bg-sunken/60 text-meta">
                  {group === "attention" ? (
                    <StatusMark tone="warning">
                      {label} · {rows.length}
                    </StatusMark>
                  ) : (
                    <span className="text-muted-foreground">
                      {label} · {rows.length}
                    </span>
                  )}
                </TableHead>
              </TableRow>
              {drawn.map((p) => (
                <ReadingRows
                  key={p.uuid}
                  parameter={p}
                  mapping={mapped.get(p.uuid)}
                  metrics={metrics}
                  problem={problems[p.uuid]}
                  open={open === p.uuid}
                  onOpen={() => onOpen(open === p.uuid ? null : p.uuid)}
                  commands={commands}
                  columns={columns}
                  writable={writable}
                  busy={busy}
                  onChange={(mapping) => onChange(p.uuid, mapping)}
                />
              ))}
            </TableBody>
          ) : null,
        )}
      </Table>
      {!found.length && (
        <p className="p-4 text-sm text-muted-foreground">No reading or metric matches “{search.trim()}”.</p>
      )}
      <div className="flex flex-col gap-1 border-t px-4 py-3 text-meta text-muted-foreground empty:hidden">
        {found.length > SHOWN && <p>Showing {SHOWN} of {found.length} readings. Search to find the others.</p>}
        {sampled && (
          <p>
            Samples are from when the device last announced what it sends, <RelativeTime at={sampled} />.
          </p>
        )}
        {unused.length > 0 && <Unused metrics={unused} />}
      </div>
    </Section>
  )
}

function Unused({ metrics }: { metrics: SparkplugMetric[] }) {
  const [all, setAll] = useState(false)
  const shown = all ? metrics : metrics.slice(0, NAMED)
  return (
    <p>
      Sent but not saved: <span className="font-mono wrap-anywhere">{shown.map((m) => m.name).join(", ")}</span>
      {metrics.length > shown.length && (
        <>
          {" "}
          <Button type="button" variant="link" size="xs" className="h-auto p-0" onClick={() => setAll(true)}>
            and {metrics.length - shown.length} more
          </Button>
        </>
      )}
      . Add a reading to the profile to save one.
    </p>
  )
}

function ReadingRows({
  parameter: p,
  mapping,
  metrics,
  problem,
  open,
  onOpen,
  commands,
  columns,
  writable,
  busy,
  onChange,
}: {
  parameter: DeviceProfileParameter
  mapping: DeviceMapping | undefined
  metrics: SparkplugMetric[] | undefined
  problem: DraftProblems["rows"][string] | undefined
  open: boolean
  onOpen: () => void
  commands: boolean
  columns: number
  writable: boolean
  busy: boolean
  onChange: (mapping: DeviceMapping | null) => void
}) {
  const metric = metrics?.find((m) => m.name === mapping?.metric)
  const sample = sampleOf(metric)
  const conversion = mapping ? activeConversion(p, mapping) : null
  const converted = conversionShort(conversion)
  const said = Object.values(problem ?? {}).filter(Boolean)
  const command = !p.accepts_command
    ? "Read only"
    : !mapping?.command_metric
      ? "Off"
      : mapping.command_metric === mapping.metric
        ? "Allowed"
        : `Sent to ${mapping.command_metric}`
  return (
    <>
      <TableRow
        className={cn(writable && !open && "cursor-pointer", open && "border-b-0 bg-muted/50")}
        // The button does this for the keyboard; the whole row is an easier target for a mouse.
        onClick={(event) => {
          if (writable && !open && !(event.target as HTMLElement).closest("button, a")) onOpen()
        }}
      >
        <TableCell className="align-top whitespace-normal">
          {mapping ? (
            <>
              <span className="font-mono text-code wrap-anywhere">{mapping.metric}</span>
              {metrics && !metric ? (
                <p className="text-meta text-destructive">The device does not send this now</p>
              ) : (
                sample !== null && (
                  <p className="text-meta text-muted-foreground">Sample {text(sample, conversion?.source_unit)}</p>
                )
              )}
            </>
          ) : writable && !open ? (
            <Button type="button" variant="outline" size="sm" disabled={busy || !metrics} onClick={onOpen}>
              Choose a metric
              <span className="sr-only"> for {p.label}</span>
            </Button>
          ) : (
            <span className="text-muted-foreground">Not connected</span>
          )}
        </TableCell>
        <TableCell className="align-top text-muted-foreground max-md:hidden">
          <ArrowRightIcon className="mt-0.5 size-4" aria-hidden="true" />
        </TableCell>
        <TableCell className="align-top whitespace-normal">
          {p.label}
          {p.unit && <span className="ml-1.5 text-muted-foreground">{p.unit}</span>}
          {conversion && converted && (
            <p className="text-meta text-muted-foreground">
              {typeof sample === "number" &&
                Number.isFinite(sample * conversion.multiplier + conversion.offset) &&
                `${text(sample * conversion.multiplier + conversion.offset, p.unit)}, `}
              converted {converted}
            </p>
          )}
          {!open && said.map((message) => <FieldError key={message}>{message}</FieldError>)}
          {commands && p.accepts_command && (
            <p className="text-meta text-muted-foreground md:hidden">Commands: {command.toLowerCase()}</p>
          )}
        </TableCell>
        {commands && (
          <TableCell className="align-top whitespace-normal max-md:hidden">
            <span className={cn("wrap-anywhere", !mapping?.command_metric && "text-muted-foreground")}>{command}</span>
          </TableCell>
        )}
        {writable && (
          <TableCell className="text-right align-top">
            <Button
              type="button"
              variant={open ? "outline" : "ghost"}
              size={open ? "sm" : "icon-sm"}
              aria-expanded={open}
              aria-label={open ? `Done with ${p.label}` : `Edit ${p.label}`}
              onClick={onOpen}
            >
              {open ? "Done" : <PencilIcon />}
            </Button>
          </TableCell>
        )}
      </TableRow>
      {open && writable && (
        <ReadingEditor
          parameter={p}
          mapping={mapping}
          metrics={metrics ?? []}
          problem={problem}
          commands={commands}
          columns={columns}
          disabled={busy}
          onChange={onChange}
        />
      )}
    </>
  )
}

function MetricPicker({
  label,
  value,
  metrics,
  fits,
  none,
  error,
  disabled,
  onChange,
}: {
  label: string
  value: string
  metrics: SparkplugMetric[]
  /** Whether a metric's type suits the reading: those that do come first. */
  fits: (metric: SparkplugMetric) => boolean
  /** The first option, for choosing nothing. */
  none?: string
  error?: string
  disabled: boolean
  onChange: (metric: string) => void
}) {
  const [search, setSearch] = useState("")
  const words = search.trim().toLowerCase()
  return (
    <SearchableSelect
      label={label}
      value={value}
      // One the device no longer sends still shows its name.
      selectedLabel={value || "Choose a metric"}
      search={search}
      onSearchChange={setSearch}
      disabled={disabled}
      error={error}
      emptyText="The device sends no metric like this."
      options={[
        ...(none ? [{ value: "", label: none }] : []),
        ...metrics
          .filter((m) => m.name.toLowerCase().includes(words))
          .sort((a, b) => Number(fits(b)) - Number(fits(a)))
          .map((m) => ({
            value: m.name,
            label: m.name,
            description: [
              sampleOf(m) !== null && `Sample ${text(sampleOf(m))}`,
              !fits(m) && `sent as ${m.datatype}, which does not suit this reading`,
            ]
              .filter(Boolean)
              .join(" · "),
          })),
      ]}
      onChange={onChange}
    />
  )
}

/**
 * An open row's fields, all on one line and each under the column it changes. Where the columns
 * are too narrow for that they stack, one under the other at one width.
 */
function ReadingEditor({
  parameter: p,
  mapping,
  metrics,
  problem,
  commands,
  columns,
  disabled,
  onChange,
}: {
  parameter: DeviceProfileParameter
  mapping: DeviceMapping | undefined
  metrics: SparkplugMetric[]
  problem: DraftProblems["rows"][string] | undefined
  commands: boolean
  columns: number
  disabled: boolean
  onChange: (mapping: DeviceMapping | null) => void
}) {
  const wide = useWide()
  const mode = mapping?.conversion_mode ?? "profile"
  // Commands that go to another metric than the reading's own, or are about to.
  const [elsewhere, setElsewhere] = useState(
    Boolean(mapping?.command_metric) && mapping?.command_metric !== mapping?.metric,
  )
  const fits = (m: SparkplugMetric) =>
    metricFits(p, m.datatype, Boolean(mapping && activeConversion(p, mapping)) || undefined)
  // "Choose a metric" is gone once its row is open, so the picker it opened takes the focus.
  const row = useRef<HTMLTableRowElement>(null)
  const unconnected = useRef(!mapping)
  useEffect(() => {
    if (unconnected.current) row.current?.querySelector<HTMLElement>("[role=combobox]")?.focus()
  }, [])

  const metric = (
    <MetricPicker
      label="Metric"
      value={mapping?.metric ?? ""}
      metrics={metrics}
      fits={fits}
      none={mapping && "Not connected"}
      error={problem?.metric}
      disabled={disabled}
      onChange={(name) => {
        if (!name || name === mapping?.command_metric) setElsewhere(false)
        onChange(
          name
            ? {
                ...mapping,
                parameter_uuid: p.uuid,
                metric: name,
                // Commands that went to the reading's own metric follow it to the new one.
                command_metric:
                  mapping?.command_metric && mapping.command_metric === mapping.metric
                    ? name
                    : (mapping?.command_metric ?? null),
              }
            : null,
        )
      }}
    />
  )
  const units = mapping && conversionEligible(p) && (
    <div className="flex flex-col gap-3">
      <Choice
        label="Units"
        value={mode === "none" && !p.ingress_conversion ? "profile" : mode}
        disabled={disabled}
        error={problem?.conversion}
        options={[
          p.ingress_conversion
            ? { value: "profile", label: `Convert as the profile says (${conversionShort(p.ingress_conversion) || "no change"})` }
            : { value: "profile", label: "Save as sent" },
          { value: "custom", label: "Convert for this device" },
          ...(p.ingress_conversion ? [{ value: "none", label: "Save as sent" }] : []),
        ]}
        onChange={(next) =>
          onChange({
            ...mapping,
            conversion_mode: next as DeviceMapping["conversion_mode"],
            ingress_conversion:
              next === "custom"
                ? (p.ingress_conversion ?? { source_unit: null, multiplier: 1, offset: 0 })
                : null,
          })
        }
      />
      {mode === "custom" && (
        <IncomingConversionFields
          toggle={false}
          compact
          value={mapping.ingress_conversion ?? null}
          storedUnit={p.unit}
          dataType={p.data_type}
          disabled={disabled}
          onChange={(value) => onChange({ ...mapping, ingress_conversion: value })}
        />
      )}
    </div>
  )
  const command = mapping && p.accepts_command && (
    <div className="flex flex-col gap-3">
      <Choice
        label="Commands"
        value={elsewhere ? "elsewhere" : mapping.command_metric ? "allowed" : "off"}
        disabled={disabled}
        error={elsewhere ? undefined : problem?.command}
        options={[
          { value: "allowed", label: "Allowed" },
          { value: "off", label: "Off" },
          { value: "elsewhere", label: "Sent to another metric" },
        ]}
        onChange={(next) => {
          setElsewhere(next === "elsewhere")
          onChange({ ...mapping, command_metric: next === "off" ? null : mapping.metric })
        }}
      />
      {elsewhere && (
        <MetricPicker
          label="Send commands to"
          // Its own metric is the way back to "Allowed", not a choice made here.
          value={mapping.command_metric === mapping.metric ? "" : (mapping.command_metric ?? "")}
          metrics={metrics.filter((m) => m.name !== mapping.metric)}
          fits={fits}
          error={problem?.command}
          disabled={disabled}
          onChange={(name) => onChange({ ...mapping, command_metric: name })}
        />
      )}
    </div>
  )

  const cell = "pt-2 pb-4 align-top whitespace-normal"
  return (
    <TableRow ref={row} className="bg-muted/50 hover:bg-muted/50">
      {wide ? (
        <>
          <TableCell className={cell}>{metric}</TableCell>
          <TableCell className={cell} />
          <TableCell className={cell}>
            {units ||
              (command && p.unit && (
                <FieldDescription className="pr-4">
                  Saved as sent, in {p.unit}. A reading that takes commands is not converted.
                </FieldDescription>
              ))}
          </TableCell>
          {commands && <TableCell className={cell}>{command}</TableCell>}
          <TableCell className={cell} />
        </>
      ) : (
        <TableCell colSpan={columns} className={cell}>
          <div className="flex max-w-md flex-col gap-4">
            {metric}
            {units}
            {command}
          </div>
        </TableCell>
      )}
    </TableRow>
  )
}
