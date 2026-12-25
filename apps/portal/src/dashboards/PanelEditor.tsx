import { useEffect, useState } from "react"
import {
  WidgetBody,
  WidgetCard,
  WidgetHeader,
  WidgetSubtitle,
} from "@iot-os/ui/components/widget-card"
import { useQuery } from "@tanstack/react-query"
import type {
  ConsumptionBucket,
  ConsumptionPeriod,
  DashboardSource,
  DashboardView,
  DashboardWidget,
} from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { PageHeader } from "@iot-os/ui/components/page-header"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import { Switch } from "@iot-os/ui/components/switch"
import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogCancel,
} from "@iot-os/ui/components/alert-dialog"
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldSet,
  FieldLegend,
} from "@iot-os/ui/components/field"
import { FormSection, ValueField } from "@iot-os/ui/components/form-fields"
import { Input } from "@iot-os/ui/components/input"
import { Textarea } from "@iot-os/ui/components/textarea"
import { Checkbox } from "@iot-os/ui/components/checkbox"
import {
  SegmentedControl,
  SegmentedControlItem,
} from "@iot-os/ui/components/segmented-control"
import { SearchableSelect } from "@iot-os/ui/components/searchable-select"
import {
  ArrowDownIcon,
  ArrowUpIcon,
  CopyIcon,
  PlusIcon,
  Trash2Icon,
} from "lucide-react"
import { api } from "../lib/api"
import { Choice, RequestError } from "../components/forms"
import { PERIOD_LABELS } from "./calendar"
import {
  appliedParameters,
  COLORS,
  NEUTRAL,
  newWidget,
  numeric,
  PANEL_LABELS,
  PRESET_LABELS,
  profilePrecision,
  sourceKey,
  thresholdError,
  widgetError,
} from "./model"
import { useDevices } from "./panelData"
import { PanelBody, widgetRegistry } from "./registry"
import { writableParameters, controlSpec } from "../controls/model"
import { isColorParameter } from "../history/model"
import { WorkflowPicker } from "./WorkflowPanelEditor"
import { VisualizationPicker } from "./VisualizationPicker"
import {
  candidatesFor,
  incompatibility,
  panelFor,
  sourceFor,
  type PanelType,
} from "./suggest"
import { LocationSettings } from "./LocationPanelEditor"
import { StateColorsSection } from "./StateColorsSection"
import { FOLLOWING_TYPES, followNewSources, useEffectiveThresholds } from "./thresholds"
import { PanelThresholds } from "../thresholds/PanelThresholds"
import { StatLookSection } from "./StatLookSection"
import type { StatSizeNote } from "./stat"

type Widget = DashboardWidget
type SetWidget = (update: (current: Widget) => Widget) => void
/** Full-page panel editor. Apply changes the dashboard draft only; Save dashboard shares it. */
export function PanelEditor({
  initial,
  org,
  view,
  window,
  dashboardName,
  backTo,
  onApply,
  onCancel,
  onDirty,
}: {
  initial: Widget
  org: string
  view: DashboardView
  window: { from: string; to: string }
  dashboardName: string
  /** Dashboard URL in edit mode; Back returns there and keeps the draft. */
  backTo: string
  onApply: (widget: Widget) => void
  onCancel: () => void
  onDirty: (dirty: boolean) => void
}) {
  const [widget, setWidget] = useState(() => structuredClone(initial))
  const [selected, setSelected] = useState(0)
  const [simulationEnabled, setSimulationEnabled] = useState(false)
  const [sample, setSample] = useState(0)
  const dirty = JSON.stringify(widget) !== JSON.stringify(initial)
  useEffect(() => {
    onDirty(dirty)
    return () => onDirty(false)
  }, [dirty, onDirty])
  const definition = widgetRegistry[widget.type]
  const source = widget.config.sources[selected]
  const error = widgetError(widget)
  const devices = useDevices(org, source ? [source.device_uuid] : [])
  const sourceDevices = useDevices(org, widget.config.sources.map((s) => s.device_uuid))
  const candidates = candidatesFor(widget.config.sources, (id) => sourceDevices(id)?.data)
  const [statSizeNote, setStatSizeNote] = useState<StatSizeNote | null>(null)
  const [pendingType, setPendingType] = useState<PanelType | null>(null)
  const profileDecimals = source
    ? profilePrecision(devices(source.device_uuid)?.data, source.parameter_uuid)
    : undefined
  const update: SetWidget = (next) => setWidget(next)
  function patchSource(patch: Partial<DashboardSource>) {
    setWidget((current) => ({
      ...current,
      config: {
        ...current.config,
        sources: current.config.sources.map((s, index) =>
          index === selected ? { ...s, ...patch } : s,
        ),
      },
    }))
  }
  /**
   * Keeps the selected parameters whenever the new type can show them, and
   * applies its profile defaults (a gauge takes the profile range). Switching
   * to a type that cannot show them asks first.
   */
  function changeType(type: PanelType, confirmed = false) {
    const keep = widget.config.sources.length > 0 && !incompatibility(type, candidates)
    if (widget.config.sources.length > 0 && !keep && !confirmed) {
      setPendingType(type)
      return
    }
    setPendingType(null)
    setWidget((current) => {
      const next = keep ? panelFor(type, candidates) : newWidget(type)
      return {
        ...next,
        id: current.id,
        title:
          current.title === PANEL_LABELS[current.type] ? next.title : current.title,
        description: current.description,
        config: keep
          ? {
              ...next.config,
              // Keep the panel's own colours, thresholds and labels.
              sources: current.config.sources,
            }
          : next.config,
      }
    })
    setSelected(0)
    setSimulationEnabled(false)
  }
  return (
    <>
      <PageHeader
        title={`Edit ${widget.title || "panel"}`}
        heading={`Edit ${definition.label} panel`}
        back={{ to: backTo, label: dashboardName }}
        meta={dirty ? <StatusMark tone="warning">Not applied</StatusMark> : null}
        actions={
          <>
            <Button variant="outline" onClick={onCancel}>
              Cancel
            </Button>
            <Button
              disabled={Boolean(error)}
              onClick={() =>
                onApply({
                  ...widget,
                  title: widget.title.trim(),
                  config: {
                    ...widget.config,
                    sources: widget.config.sources.map((s) => ({
                      ...s,
                      thresholds: [...s.thresholds].sort((a, b) => a.value - b.value),
                    })),
                  },
                })
              }
            >
              Apply to dashboard
            </Button>
          </>
        }
      >
      </PageHeader>
      <div className="grid gap-6 p-4 md:p-(--page-gutter) lg:grid-cols-[minmax(0,1fr)_minmax(18rem,24rem)]">
        <div className="flex min-w-0 flex-col gap-6">
          {error && (
            <p role="status" className="text-sm text-muted-foreground">
              {error}
            </p>
          )}
          <FormSection level={2}
            title="Preview"
            actions={
              <span className="text-xs text-muted-foreground">
                {simulationEnabled
                  ? "Simulation"
                  : definition.mode === "latest"
                    ? "Latest values"
                    : widget.type === "consumption" && (widget.config.period ?? "dashboard") !== "dashboard"
                      ? PERIOD_LABELS[widget.config.period!]
                    : view.range.mode === "relative"
                      ? PRESET_LABELS[view.range.preset]
                      : "Fixed range"}
              </span>
            }
          >
            <WidgetCard className="h-96">
              <WidgetHeader>
                <div className="min-w-0 flex-1">
                  <p data-slot="widget-title" className="skin-label truncate text-heading">
                    {widget.title || "Untitled panel"}
                  </p>
                  {widget.description && (
                    <WidgetSubtitle>{widget.description}</WidgetSubtitle>
                  )}
                </div>
              </WidgetHeader>
              <WidgetBody className="overflow-auto">
                <PanelBody
                  preview
                  onStatSize={setStatSizeNote}
                  org={org}
                  widget={widget}
                  view={view}
                  window={window}
                  simulation={
                    simulationEnabled && source
                      ? { source: sourceKey(source), value: sample }
                      : undefined
                  }
                />
              </WidgetBody>
            </WidgetCard>
            {widget.type === "status" && source && numeric(source) && (
              <FieldGroup>
                <Field orientation="horizontal">
                  <Checkbox
                    id="simulate-panel"
                    checked={simulationEnabled}
                    onCheckedChange={(checked) =>
                      setSimulationEnabled(checked === true)
                    }
                  />
                  <FieldLabel htmlFor="simulate-panel">
                    Simulate a value for {source.label}
                  </FieldLabel>
                </Field>
                {simulationEnabled && (
                  <Field>
                    <FieldLabel htmlFor="simulation-value">
                      Sample value · simulation only
                    </FieldLabel>
                    <Input
                      id="simulation-value"
                      type="number"
                      step="any"
                      value={Number.isFinite(sample) ? sample : ""}
                      onChange={(e) =>
                        setSample(
                          e.target.value === "" ? NaN : Number(e.target.value),
                        )
                      }
                    />
                    <FieldDescription>
                      Only the preview changes. Real telemetry is never edited.
                    </FieldDescription>
                  </Field>
                )}
              </FieldGroup>
            )}
          </FormSection>
          {definition.editor === "parameter-panel" && (
            <DataSection
              org={org}
              widget={widget}
              update={update}
              onSelect={setSelected}
            />
          )}
          {definition.editor === "devices" && (
            <DevicesSection org={org} widget={widget} update={update} />
          )}
        </div>
        <div className="flex min-w-0 flex-col gap-6 lg:border-l lg:pl-6 [&>section+section]:border-t [&>section+section]:pt-6">
          <section aria-label="Visualization" className="flex flex-col gap-3">
            <VisualizationPicker
              value={widget.type}
              candidates={candidates}
              onChange={(type) => changeType(type)}
            />
          </section>
          <FormSection level={2} title="Panel">
            <FieldGroup>
              <Field data-invalid={!widget.title.trim()}>
                <FieldLabel htmlFor="panel-title">Panel title</FieldLabel>
                <Input
                  id="panel-title"
                  value={widget.title}
                  maxLength={120}
                  aria-invalid={!widget.title.trim()}
                  aria-describedby={widget.title.trim() ? undefined : "panel-title-error"}
                  onChange={(e) => setWidget({ ...widget, title: e.target.value })}
                />
                {!widget.title.trim() && (
                  <FieldError id="panel-title-error">Enter a panel title.</FieldError>
                )}
              </Field>
              <Field>
                <FieldLabel htmlFor="panel-description">Description</FieldLabel>
                <Textarea
                  id="panel-description"
                  value={widget.description}
                  maxLength={1000}
                  onChange={(e) =>
                    setWidget({ ...widget, description: e.target.value })
                  }
                />
              </Field>
              {widget.type === "text" && (
                <Field data-invalid={!widget.config.text?.trim()}>
                  <FieldLabel htmlFor="panel-text">Text</FieldLabel>
                  <Textarea
                    id="panel-text"
                    className="min-h-40"
                    value={widget.config.text ?? ""}
                    maxLength={4000}
                    aria-invalid={!widget.config.text?.trim()}
                    aria-describedby={
                      widget.config.text?.trim()
                        ? "panel-text-help"
                        : "panel-text-help panel-text-error"
                    }
                    onChange={(e) =>
                      setWidget({
                        ...widget,
                        config: { ...widget.config, text: e.target.value },
                      })
                    }
                  />
                  <FieldDescription id="panel-text-help">
                    Plain text, up to 4000 characters.
                  </FieldDescription>
                  {!widget.config.text?.trim() && (
                    <FieldError id="panel-text-error">Enter the panel text.</FieldError>
                  )}
                </Field>
              )}
              {widget.type === "location" && <LocationSettings org={org} widget={widget} onChange={setWidget} />}
              {(definition.editor === "workflow-panel" || (widget.type === "location" && Boolean(widget.config.workflow_uuid))) && (
                <WorkflowPicker
                  org={org}
                  widget={widget}
                  onChange={(workflow_uuid) =>
                    setWidget({ ...widget, config: { sources: [], workflow_uuid } })
                  }
                />
              )}
            </FieldGroup>
          </FormSection>
          {widget.type === "status" && (
            <StatLookSection
              config={widget.config}
              size={statSizeNote}
              onChange={(config) => setWidget({ ...widget, config })}
            />
          )}
          {definition.editor === "parameter-panel" && (
            <FormSection level={2} title={widget.type === "status" ? "Each reading" : "Display"}>
              {widget.type === "gauge" && (
                <FieldGroup className="grid grid-cols-2 gap-3">
                  {(["min", "max"] as const).map((key) => (
                    <Field key={key} data-invalid={Boolean(error?.includes("maximum"))}>
                      <FieldLabel htmlFor={`gauge-${key}`}>
                        {key === "min" ? "Minimum" : "Maximum"}
                      </FieldLabel>
                      <Input
                        id={`gauge-${key}`}
                        type="number"
                        step="any"
                        value={
                          Number.isFinite(widget.config[key])
                            ? widget.config[key]
                            : ""
                        }
                        onChange={(e) =>
                          setWidget({
                            ...widget,
                            config: {
                              ...widget.config,
                              [key]: e.target.value === "" ? NaN : Number(e.target.value),
                            },
                          })
                        }
                      />
                    </Field>
                  ))}
                  <Field className="col-span-2">
                    <Field orientation="horizontal">
                      <Switch
                        id="range-labels"
                        aria-describedby="range-labels-help"
                        checked={widget.config.range_labels !== false}
                        onCheckedChange={(shown) => {
                          // Shown is the absent key, so turning it back on leaves nothing behind.
                          const { range_labels: _off, ...config } = widget.config
                          setWidget({ ...widget, config: shown ? config : { ...config, range_labels: false } })
                        }}
                      />
                      <FieldLabel htmlFor="range-labels">Show range values</FieldLabel>
                    </Field>
                    <FieldDescription id="range-labels-help">
                      Writes each range&apos;s limit beside its mark on the gauge.
                    </FieldDescription>
                  </Field>
                </FieldGroup>
              )}
              {widget.type === "consumption" && (
                <FieldGroup>
                  <Choice
                    label="Period"
                    value={widget.config.period ?? "dashboard"}
                    options={Object.entries(PERIOD_LABELS).map(([value, label]) => ({ value, label }))}
                    onChange={(period) =>
                      setWidget({
                        ...widget,
                        // Calendar periods choose their own bars.
                        config: { ...widget.config, period: period as ConsumptionPeriod, bucket: "auto" },
                      })
                    }
                    help="Today, weeks and months start at midnight in each device's site time zone."
                  />
                  {(widget.config.period ?? "dashboard") === "dashboard" && (
                    <Choice
                      label="Bars"
                      value={widget.config.bucket ?? "auto"}
                      options={[
                        { value: "auto", label: "Automatic" },
                        { value: "15m", label: "Every 15 minutes" },
                        { value: "1h", label: "Hourly" },
                        { value: "1d", label: "Daily" },
                        { value: "1w", label: "Weekly, from Monday" },
                        { value: "1mo", label: "Monthly" },
                      ]}
                      onChange={(bucket) =>
                        setWidget({ ...widget, config: { ...widget.config, bucket: bucket as ConsumptionBucket } })
                      }
                      help="Automatic picks a bar size from the dashboard time range."
                    />
                  )}
                </FieldGroup>
              )}
              {widget.type === "timeseries" && (
                <Field>
                  <Field orientation="horizontal">
                    <Switch
                      id="alert-limits"
                      aria-describedby="alert-limits-help"
                      checked={widget.config.alert_limits !== false}
                      onCheckedChange={(shown) => {
                        // Shown is the absent key, so turning it back on leaves nothing behind.
                        const { alert_limits: _off, ...config } = widget.config
                        setWidget({ ...widget, config: shown ? config : { ...config, alert_limits: false } })
                      }}
                    />
                    <FieldLabel htmlFor="alert-limits">Show alert limits</FieldLabel>
                  </Field>
                  <FieldDescription id="alert-limits-help">
                    Draws the value each running automation alerts at on these readings. They follow the
                    automation; this panel&apos;s own thresholds are separate.
                  </FieldDescription>
                </Field>
              )}
              {widget.type === "controls" && (
                <Field>
                  <FieldLabel>Cards per row</FieldLabel>
                  <SegmentedControl
                    value={String(widget.config.columns ?? 1)}
                    onValueChange={(value) => {
                      if (!value) return
                      setWidget({
                        ...widget,
                        config: {
                          ...widget.config,
                          columns:
                            value === "auto"
                              ? "auto"
                              : (Number(value) as 1 | 2 | 3 | 4),
                        },
                      })
                    }}
                    aria-label="Cards per row"
                    wrap
                  >
                    {["auto", "1", "2", "3", "4"].map((value) => (
                      <SegmentedControlItem key={value} value={value}>
                        {value === "auto" ? "Auto" : value}
                      </SegmentedControlItem>
                    ))}
                  </SegmentedControl>
                  <FieldDescription>
                    Cards collapse to fewer columns when the panel is narrow.
                  </FieldDescription>
                </Field>
              )}
              <SourcePicker widget={widget} selected={selected} onSelect={(index) => {
                setSelected(index)
                setSimulationEnabled(false)
              }} />
              {source ? (
                <FieldGroup>
                  <Field>
                    <FieldLabel htmlFor="source-label">Display label</FieldLabel>
                    <Input
                      id="source-label"
                      value={source.label}
                      maxLength={120}
                      onChange={(e) => patchSource({ label: e.target.value })}
                    />
                  </Field>
                  <ValueField
                    label="Profile unit"
                    value={source.unit ?? "No unit"}
                    help="Set by the device profile; the dashboard never converts it."
                  />
                  {numeric(source) && widget.type !== "controls" && (
                    <Field>
                      <FieldLabel htmlFor="source-precision">Decimal places</FieldLabel>
                      <Input
                        id="source-precision"
                        type="number"
                        min={0}
                        max={10}
                        step={1}
                        placeholder={
                          profileDecimals === undefined
                            ? "Profile default"
                            : `Profile: ${profileDecimals}`
                        }
                        value={source.precision ?? ""}
                        onChange={(e) =>
                          patchSource({
                            precision:
                              e.target.value === "" ? null : Number(e.target.value),
                          })
                        }
                      />
                    </Field>
                  )}
                  {widget.type === "status" && numeric(source) && (
                    <Field>
                      <Field orientation="horizontal">
                        <Switch
                          id="source-shorten"
                          aria-describedby="source-shorten-help"
                          checked={source.shorten === true}
                          onCheckedChange={(shorten) => {
                            // In full is the absent key, so turning it off leaves nothing behind.
                            const { shorten: _was, ...plain } = source
                            const next = shorten ? { ...plain, shorten: true } : plain
                            setWidget({
                              ...widget,
                              config: {
                                ...widget.config,
                                sources: widget.config.sources.map((s, index) => (index === selected ? next : s)),
                              },
                            })
                          }}
                        />
                        <FieldLabel htmlFor="source-shorten">Shorten large numbers</FieldLabel>
                      </Field>
                      <FieldDescription id="source-shorten-help">
                        12,480 Wh becomes 12.5 kWh, and 12,480 L becomes 12.5K L.
                      </FieldDescription>
                    </Field>
                  )}
                  {widget.type === "timeseries" && (
                    <Field>
                      <FieldLabel htmlFor="series-color">Series colour</FieldLabel>
                      <Input
                        id="series-color"
                        type="color"
                        value={source.color}
                        onChange={(e) => patchSource({ color: e.target.value })}
                      />
                    </Field>
                  )}
                </FieldGroup>
              ) : (
                <p className="text-sm text-muted-foreground">
                  Add a parameter under Data first.
                </p>
              )}
            </FormSection>
          )}
          {FOLLOWING_TYPES.includes(widget.type) && (
            <PanelThresholds
              org={org}
              type={widget.type}
              source={source}
              device={source ? devices(source.device_uuid)?.data : undefined}
              patchSource={patchSource}
              own={
                widget.type === "state_history" ? (
                  <StateColorsSection
                    source={source}
                    device={source ? devices(source.device_uuid)?.data : undefined}
                    patchSource={patchSource}
                  />
                ) : (
                  <ThresholdsSection widget={widget} source={source} update={update} patchSource={patchSource} />
                )
              }
            />
          )}
        </div>
      </div>
      <AlertDialog open={pendingType !== null} onOpenChange={(open) => !open && setPendingType(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              Switch to {pendingType ? PANEL_LABELS[pendingType] : ""}?
            </AlertDialogTitle>
            <AlertDialogDescription>
              {pendingType && incompatibility(pendingType, candidates)}{" "}
              The {widget.config.sources.length === 1 ? "selected parameter" : `${widget.config.sources.length} selected parameters`} will be removed from this panel.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Keep {PANEL_LABELS[widget.type]}</AlertDialogCancel>
            <Button variant="destructive" onClick={() => pendingType && changeType(pendingType, true)}>
              Switch and remove parameters
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}

function SourcePicker({
  widget,
  selected,
  onSelect,
}: {
  widget: Widget
  selected: number
  onSelect: (index: number) => void
}) {
  const [search, setSearch] = useState("")
  const source = widget.config.sources[selected]
  return (
    <SearchableSelect
      label="Configure parameter"
      value={source ? sourceKey(source) : ""}
      onChange={(key) =>
        onSelect(widget.config.sources.findIndex((s) => sourceKey(s) === key))
      }
      search={search}
      onSearchChange={setSearch}
      options={widget.config.sources
        .filter((s) =>
          `${s.label} ${s.device_name}`.toLowerCase().includes(search.toLowerCase()),
        )
        .map((s) => ({
          value: sourceKey(s),
          label: `${s.label} · ${s.device_name ?? "Device"}`,
        }))}
      disabled={!widget.config.sources.length}
    />
  )
}

/** Device and parameter pickers plus the ordered source list. */
function DataSection({
  org,
  widget,
  update,
  onSelect,
}: {
  org: string
  widget: Widget
  update: SetWidget
  onSelect: (index: number) => void
}) {
  const [deviceId, setDeviceId] = useState("")
  const [parameterId, setParameterId] = useState("")
  const [deviceSearch, setDeviceSearch] = useState("")
  const [parameterSearch, setParameterSearch] = useState("")
  const [page, setPage] = useState(1)
  const devices = useQuery({
    queryKey: ["dashboard-devices", org, deviceSearch, page],
    queryFn: () => api.devices(org, { search: deviceSearch, page }),
    staleTime: 10000,
  })
  const device = useQuery({
    queryKey: ["dashboard-device", org, deviceId],
    queryFn: () => api.device(org, deviceId),
    enabled: Boolean(deviceId),
    staleTime: 30000,
  })
  const parameters =
    widget.type === "controls"
      ? writableParameters(device.data).filter(
          (parameter) => controlSpec(parameter).kind !== "unsupported",
        )
      : appliedParameters(device.data)
  const limit = widget.type === "gauge" || widget.type === "consumption" ? 4 : 100
  const chosenThresholds = useEffectiveThresholds(org, deviceId ? [deviceId] : [])
  function addSource() {
    const parameter = parameters.find((p) => p.uuid === parameterId)
    if (!parameter || !device.data) return
    const next: DashboardSource = sourceFor(
      { uuid: deviceId, name: device.data.name },
      parameter,
      widget.config.sources.length,
    )
    if (widget.config.sources.some((s) => sourceKey(s) === sourceKey(next)))
      return
    onSelect(widget.config.sources.length)
    // A reading with thresholds is followed from the start.
    const [added] = followNewSources({ ...widget, config: { ...widget.config, sources: [next] } }, chosenThresholds).config.sources
    update((current) => ({
      ...current,
      config: { ...current.config, sources: [...current.config.sources, added] },
    }))
    setParameterId("")
    setParameterSearch("")
  }
  function move(index: number, direction: number) {
    const sources = [...widget.config.sources]
    ;[sources[index], sources[index + direction]] = [
      sources[index + direction],
      sources[index],
    ]
    update((current) => ({ ...current, config: { ...current.config, sources } }))
    onSelect(index + direction)
  }
  return (
    <FormSection level={2} title="Data">
      <FieldGroup className="grid gap-3 md:grid-cols-[1fr_1fr_auto] md:items-end">
        <SearchableSelect
          label="Device"
          value={deviceId}
          onChange={(id) => {
            setDeviceId(id)
            setParameterId("")
            setParameterSearch("")
          }}
          search={deviceSearch}
          onSearchChange={(search) => {
            setDeviceSearch(search)
            setPage(1)
          }}
          options={(devices.data?.data ?? []).map((d) => ({
            value: d.uuid,
            label: d.name,
          }))}
          loading={devices.isFetching}
          page={page}
          hasNextPage={page < (devices.data?.meta.last_page ?? 1)}
          onPageChange={setPage}
        />
        <SearchableSelect
          label="Parameter"
          value={parameterId}
          onChange={setParameterId}
          search={parameterSearch}
          onSearchChange={setParameterSearch}
          disabled={!deviceId}
          options={parameters
            .filter(
              (p) =>
                (!["timeseries", "gauge", "consumption"].includes(widget.type) ||
                  ["number", "integer"].includes(p.data_type)) &&
                (widget.type !== "consumption" || p.kind === "counter") &&
                (widget.type !== "state_history" ||
                  ["boolean", "enum"].includes(p.data_type)) &&
                (widget.type !== "color_history" || isColorParameter(p)) &&
                `${p.label} ${p.key} ${p.unit ?? ""}`
                  .toLowerCase()
                  .includes(parameterSearch.toLowerCase()),
            )
            .map((p) => ({
              value: p.uuid,
              label: `${p.label} · ${p.key}${p.unit ? " · " + p.unit : ""}`,
            }))}
          loading={Boolean(deviceId) && device.isPending}
          emptyText="No matching applied parameters."
        />
        <Button
          type="button"
          variant="outline"
          disabled={
            !parameterId ||
            widget.config.sources.length >= limit ||
            widget.config.sources.some(
              (s) => s.device_uuid === deviceId && s.parameter_uuid === parameterId,
            )
          }
          onClick={addSource}
        >
          <PlusIcon data-icon="inline-start" />
          Add parameter
        </Button>
      </FieldGroup>
      <FieldDescription>
        Parameters come from the applied profile, even before their first reading.
        {widget.type === "gauge" && " A gauge shows up to 4."}
        {widget.type === "consumption" && " Consumption uses counters, up to 4 with one unit."}
      </FieldDescription>
      <RequestError error={devices.error ?? device.error} />
      {widget.config.sources.length > 0 && (
        <ul aria-label="Panel parameters" className="flex flex-col border-t">
          {widget.config.sources.map((s, index) => (
            <li
              key={sourceKey(s)}
              className="flex min-h-(--row-h) items-center gap-2 border-b py-1"
            >
              <div className="min-w-0 flex-1">
                <p className="truncate text-sm">{s.label}</p>
                <p className="truncate text-xs text-muted-foreground">
                  {s.device_name} · {s.unit ?? "No unit"}
                </p>
              </div>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={`Move ${s.label} up`}
                disabled={index === 0}
                onClick={() => move(index, -1)}
              >
                <ArrowUpIcon />
              </Button>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={`Move ${s.label} down`}
                disabled={index === widget.config.sources.length - 1}
                onClick={() => move(index, 1)}
              >
                <ArrowDownIcon />
              </Button>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={`Remove ${s.label}`}
                onClick={() => {
                  update((current) => ({
                    ...current,
                    config: {
                      ...current.config,
                      sources: current.config.sources.filter((_, i) => i !== index),
                    },
                  }))
                  onSelect(0)
                }}
              >
                <Trash2Icon />
              </Button>
            </li>
          ))}
        </ul>
      )}
    </FormSection>
  )
}

/** Device health panels list devices, not parameters. */
function DevicesSection({
  org,
  widget,
  update,
}: {
  org: string
  widget: Widget
  update: SetWidget
}) {
  const [deviceId, setDeviceId] = useState("")
  const [search, setSearch] = useState("")
  const [page, setPage] = useState(1)
  const devices = useQuery({
    queryKey: ["dashboard-devices", org, search, page],
    queryFn: () => api.devices(org, { search, page }),
    staleTime: 10000,
  })
  const chosen = widget.config.devices ?? []
  const option = devices.data?.data.find((d) => d.uuid === deviceId)
  return (
    <FormSection level={2} title="Devices">
      <FieldGroup className="grid gap-3 md:grid-cols-[1fr_auto] md:items-end">
        <SearchableSelect
          label="Device"
          value={deviceId}
          onChange={setDeviceId}
          search={search}
          onSearchChange={(value) => {
            setSearch(value)
            setPage(1)
          }}
          options={(devices.data?.data ?? []).map((d) => ({
            value: d.uuid,
            label: d.name,
          }))}
          loading={devices.isFetching}
          page={page}
          hasNextPage={page < (devices.data?.meta.last_page ?? 1)}
          onPageChange={setPage}
        />
        <Button
          type="button"
          variant="outline"
          disabled={
            !option ||
            chosen.length >= 50 ||
            chosen.some((d) => d.device_uuid === deviceId)
          }
          onClick={() => {
            if (!option) return
            update((current) => ({
              ...current,
              config: {
                ...current.config,
                devices: [
                  ...(current.config.devices ?? []),
                  { device_uuid: option.uuid, device_name: option.name },
                ],
              },
            }))
            setDeviceId("")
          }}
        >
          <PlusIcon data-icon="inline-start" />
          Add device
        </Button>
      </FieldGroup>
      <RequestError error={devices.error} />
      {chosen.length > 0 && (
        <ul aria-label="Panel devices" className="flex flex-col border-t">
          {chosen.map((d) => (
            <li
              key={d.device_uuid}
              className="flex h-(--row-h) items-center gap-2 border-b text-sm"
            >
              <span className="min-w-0 flex-1 truncate">
                {d.device_name ?? "Device"}
              </span>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={`Remove ${d.device_name ?? "device"}`}
                onClick={() =>
                  update((current) => ({
                    ...current,
                    config: {
                      ...current.config,
                      devices: (current.config.devices ?? []).filter(
                        (item) => item.device_uuid !== d.device_uuid,
                      ),
                    },
                  }))
                }
              >
                <Trash2Icon />
              </Button>
            </li>
          ))}
        </ul>
      )}
    </FormSection>
  )
}

function ThresholdsSection({
  widget,
  source,
  update,
  patchSource,
}: {
  widget: Widget
  source?: DashboardSource
  update: SetWidget
  patchSource: (patch: Partial<DashboardSource>) => void
}) {
  const [copyOpen, setCopyOpen] = useState(false)
  const [targets, setTargets] = useState<string[]>([])
  const issue = source ? thresholdError(source) : null
  return (
    <FormSection level={2} title="Thresholds">
      {source && numeric(source) ? (
        <FieldGroup>
          <FieldDescription>
            Rules for {source.label} only. Lower bounds are inclusive. Colours
            are display rules, not alarms.
          </FieldDescription>
          <FieldSet>
            <FieldLegend>Base band</FieldLegend>
            <FieldDescription>
              {source.thresholds.some((t) => Number.isFinite(t.value))
                ? `Values below ${Math.min(...source.thresholds.map((t) => t.value).filter(Number.isFinite))}`
                : "All values until a threshold is added"}
            </FieldDescription>
            <FieldGroup className="grid grid-cols-[1fr_5rem] gap-3">
              <Field>
                <FieldLabel htmlFor="base-label">Label</FieldLabel>
                <Input
                  id="base-label"
                  maxLength={80}
                  value={source.base.label}
                  onChange={(e) =>
                    patchSource({ base: { ...source.base, label: e.target.value } })
                  }
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="base-color">Colour</FieldLabel>
                <Input
                  id="base-color"
                  type="color"
                  value={source.base.color}
                  onChange={(e) =>
                    patchSource({ base: { ...source.base, color: e.target.value } })
                  }
                />
              </Field>
            </FieldGroup>
          </FieldSet>
          {source.thresholds.map((rule, index) => {
            const next = source.thresholds
              .filter((t) => t.value > rule.value)
              .sort((a, b) => a.value - b.value)[0]
            const patchRule = (patch: Partial<typeof rule>) =>
              patchSource({
                thresholds: source.thresholds.map((t, i) =>
                  i === index ? { ...t, ...patch } : t,
                ),
              })
            return (
              <FieldSet key={index} className="border-t pt-3">
                <FieldLegend>Band {index + 1}</FieldLegend>
                <FieldDescription>
                  {Number.isFinite(rule.value)
                    ? `${rule.value} ≤ value${next ? ` < ${next.value}` : ", no upper limit"}`
                    : "Enter a boundary"}
                </FieldDescription>
                <FieldGroup className="grid grid-cols-[1fr_1fr_4rem] gap-2">
                  <Field data-invalid={Boolean(issue)}>
                    <FieldLabel htmlFor={`threshold-${index}`}>From</FieldLabel>
                    <Input
                      id={`threshold-${index}`}
                      type="number"
                      step="any"
                      value={Number.isFinite(rule.value) ? rule.value : ""}
                      aria-invalid={Boolean(issue)}
                      onChange={(e) =>
                        patchRule({
                          value: e.target.value === "" ? NaN : Number(e.target.value),
                        })
                      }
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor={`threshold-label-${index}`}>Label</FieldLabel>
                    <Input
                      id={`threshold-label-${index}`}
                      value={rule.label}
                      maxLength={80}
                      onChange={(e) => patchRule({ label: e.target.value })}
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor={`threshold-color-${index}`}>Colour</FieldLabel>
                    <Input
                      id={`threshold-color-${index}`}
                      type="color"
                      value={rule.color}
                      onChange={(e) => patchRule({ color: e.target.value })}
                    />
                  </Field>
                </FieldGroup>
                <Button
                  variant="ghost"
                  size="sm"
                  className="self-start"
                  onClick={() =>
                    patchSource({
                      thresholds: source.thresholds.filter((_, i) => i !== index),
                    })
                  }
                >
                  <Trash2Icon data-icon="inline-start" />
                  Remove band {index + 1}
                </Button>
              </FieldSet>
            )
          })}
          {issue && <FieldError>{issue}</FieldError>}
          <div className="flex flex-wrap gap-2">
            <Button
              variant="outline"
              disabled={source.thresholds.length >= 100}
              onClick={() =>
                patchSource({
                  thresholds: [
                    ...source.thresholds,
                    {
                      value: NaN,
                      label: `Band ${source.thresholds.length + 1}`,
                      color: COLORS[source.thresholds.length % COLORS.length],
                    },
                  ],
                })
              }
            >
              <PlusIcon data-icon="inline-start" />
              Add threshold
            </Button>
            <Button
              variant="outline"
              disabled={
                Boolean(issue) || widget.config.sources.filter(numeric).length < 2
              }
              onClick={() => {
                setTargets([])
                setCopyOpen(true)
              }}
            >
              <CopyIcon data-icon="inline-start" />
              Copy thresholds
            </Button>
          </div>
        </FieldGroup>
      ) : (
        <p className="text-sm text-muted-foreground">
          Choose a numeric parameter to set threshold bands.
        </p>
      )}
      <AlertDialog open={copyOpen} onOpenChange={setCopyOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Copy thresholds from {source?.label}</AlertDialogTitle>
            <AlertDialogDescription>
              Replace the Base band and all threshold rules on the selected
              parameters in this draft. Check the target units before copying.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <FieldSet>
            <FieldLegend>Destination parameters</FieldLegend>
            <FieldGroup>
              {widget.config.sources
                .filter(
                  (s) => numeric(s) && sourceKey(s) !== (source && sourceKey(source)),
                )
                .map((s) => (
                  <Field key={sourceKey(s)} orientation="horizontal">
                    <Checkbox
                      id={`copy-${s.parameter_uuid}-${s.device_uuid}`}
                      checked={targets.includes(sourceKey(s))}
                      onCheckedChange={(checked) =>
                        setTargets(
                          checked
                            ? [...targets, sourceKey(s)]
                            : targets.filter((id) => id !== sourceKey(s)),
                        )
                      }
                    />
                    <FieldLabel htmlFor={`copy-${s.parameter_uuid}-${s.device_uuid}`}>
                      {s.label} · {s.unit ?? "No unit"}
                    </FieldLabel>
                  </Field>
                ))}
            </FieldGroup>
          </FieldSet>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <Button
              disabled={!targets.length}
              onClick={() => {
                if (source)
                  update((current) => ({
                    ...current,
                    config: {
                      ...current.config,
                      sources: current.config.sources.map((s) =>
                        targets.includes(sourceKey(s))
                          ? {
                              ...s,
                              follow_thresholds: undefined,
                              range_colors: undefined,
                              base: { ...source.base },
                              thresholds: source.thresholds.map((t) => ({ ...t })),
                            }
                          : s,
                      ),
                    },
                  }))
                setCopyOpen(false)
              }}
            >
              Replace selected thresholds
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </FormSection>
  )
}
