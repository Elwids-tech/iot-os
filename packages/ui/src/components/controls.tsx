import * as React from "react"
import { MinusIcon, PencilIcon, PlusIcon } from "lucide-react"

import { Button } from "@iot-os/ui/components/button"
import {
  ControlFoot,
  ControlInput,
  ControlNote,
  ControlNotes,
  ControlTile,
  ControlValue,
  type ControlProps,
} from "@iot-os/ui/components/control-tile"
import { SearchableSelect } from "@iot-os/ui/components/searchable-select"
import { SegmentedControl, SegmentedControlItem } from "@iot-os/ui/components/segmented-control"
import { Switch } from "@iot-os/ui/components/switch"
import { useControlDraft, type ControlDraft } from "@iot-os/ui/hooks/use-control-draft"
import { useDragSurface } from "@iot-os/ui/hooks/use-drag-surface"
import { barShare, barStep, barValue, controlNumber, stepValue, type ControlRange } from "@iot-os/ui/lib/control"
import { cn } from "@iot-os/ui/lib/utils"

/** Slider, choices, list, text and colour are one height and one corner. */
const BAR = "h-[2.25rem] w-full rounded-box"

/** On or off. The word says which, so it is never read from the colour alone. */
export function SwitchControl({
  name,
  nameHidden,
  value,
  labels = { on: "On", off: "Off" },
  state = "ready",
  onSet,
  onDirty,
  live,
  error,
  note,
  children,
  className,
}: ControlProps & {
  /** What the device reports; null when it has reported nothing. */
  value: boolean | null
  labels?: { on: string; off: string }
}) {
  const id = React.useId()
  const draft = useControlDraft({ text: String(value ?? ""), live, error, inert: state !== "ready", onSet, onDirty })
  const none = value === null && state !== "ready"
  return (
    <ControlTile
      name={name}
      nameHidden={nameHidden}
      className={className}
      value={
        <ControlValue word quiet={state === "off" && !none}>
          {value === null ? "–" : value ? labels.on : labels.off}
        </ControlValue>
      }
      action={
        state === "view" ? null : none ? (
          <span aria-hidden className="h-[30px] w-[52px] shrink-0 rounded-full border-[1.5px] border-dashed border-input" />
        ) : (
          <Switch
            size="lg"
            aria-label={name}
            aria-describedby={draft.error ? id : undefined}
            checked={value === true}
            // Never `disabled` while a change is on its way: the focus would be lost with it.
            disabled={state === "off"}
            aria-disabled={draft.blocked || undefined}
            onCheckedChange={(checked) => void draft.commit(String(checked))}
          />
        )
      }
      note={<ControlNotes id={id} draft={draft} sending={draft.sending === "true" ? labels.on : labels.off} note={note} waiting={state === "waiting"} />}
    >
      {children}
    </ControlTile>
  )
}

/** The value of a number or a bar, typed over in place. */
function NumberValue({
  name,
  value,
  unit,
  range,
  integer,
  draft,
  quiet,
  live,
  describedBy,
}: {
  name: string
  value: number | null
  unit?: string | null
  range: ControlRange
  integer?: boolean
  draft: ControlDraft
  quiet: boolean
  live?: boolean
  describedBy?: string
}) {
  const now = draft.draft === null ? value : draft.draft.trim() === "" ? null : Number(draft.draft)
  const press = (direction: 1 | -1) => draft.pick(controlNumber(stepValue(now, direction, range)))
  return (
    <ControlInput
      role="spinbutton"
      aria-label={unit ? `${name} (${unit})` : name}
      aria-valuenow={now !== null && Number.isFinite(now) ? now : undefined}
      aria-valuemin={range.min}
      aria-valuemax={range.max}
      aria-describedby={describedBy}
      // The digits of a phone's number pad have no minus sign.
      inputMode={range.min !== undefined && range.min >= 0 ? (integer ? "numeric" : "decimal") : "text"}
      value={draft.shown}
      unit={unit}
      quiet={quiet}
      inert={draft.blocked}
      editing={draft.dirty}
      invalid={Boolean(draft.error)}
      onChange={(event) => draft.edit(event.target.value)}
      onBlur={() => {
        // A live number shows what the form made of it once the person is done typing.
        if (live) draft.discard()
      }}
      onKeyDown={(event) => {
        if (event.key === "Enter" && !live) {
          event.preventDefault()
          void draft.commit()
        } else if (event.key === "Escape" && draft.dirty) {
          event.preventDefault()
          event.stopPropagation()
          draft.discard()
        } else if ((event.key === "ArrowUp" || event.key === "ArrowDown") && !draft.blocked) {
          event.preventDefault()
          press(event.key === "ArrowUp" ? 1 : -1)
        }
      }}
    />
  )
}

const withUnit = (value: number | null, unit?: string | null) =>
  value === null ? null : (
    <>
      Now {controlNumber(value)}
      {unit ? ` ${unit}` : ""}
    </>
  )

/** "16 to 28 °C", or the one limit there is. */
function rangeWords({ min, max }: ControlRange, unit?: string | null) {
  const end = unit ? ` ${unit}` : ""
  if (min !== undefined && max !== undefined) return `${controlNumber(min)} to ${controlNumber(max)}${end}`
  if (min !== undefined) return `${controlNumber(min)}${end} or more`
  if (max !== undefined) return `${controlNumber(max)}${end} or less`
  return null
}

type NumericProps = ControlProps & {
  value: number | null
  unit?: string | null
  /** Whole numbers only. */
  integer?: boolean
}

/** A number, typed in place or stepped. Nothing is taken until Set or Enter. */
export function NumberControl({
  name,
  nameHidden,
  value,
  unit,
  integer,
  min,
  max,
  step,
  state = "ready",
  onSet,
  onDirty,
  live,
  error,
  note,
  children,
  className,
}: NumericProps & ControlRange) {
  const id = React.useId()
  const range = { min, max, step }
  const draft = useControlDraft({ text: value === null ? "" : controlNumber(value), live, error, inert: state !== "ready", onSet, onDirty })
  const none = value === null && state !== "ready"
  const quiet = state === "off" && !none
  const typed = draft.draft === null ? value : draft.draft.trim() === "" ? null : Number(draft.draft)
  const press = (direction: 1 | -1) => {
    if (!draft.blocked) draft.pick(controlNumber(stepValue(typed, direction, range)))
  }
  const words = rangeWords(range, unit)
  return (
    <ControlTile
      name={name}
      nameHidden={nameHidden}
      className={className}
      value={
        state === "view" || none ? (
          <ControlValue unit={value === null ? null : unit}>{value === null ? "–" : controlNumber(value)}</ControlValue>
        ) : (
          <NumberValue {...{ name, value, unit, range, integer, draft, quiet, live }} describedBy={draft.error ? id : undefined} />
        )
      }
      action={
        state === "view" || none ? null : (
          <div className="flex shrink-0 gap-1 max-md:gap-2">
            {([-1, 1] as const).map((direction) => (
              <Button
                key={direction}
                type="button"
                variant="outline"
                size="icon-lg"
                aria-label={`${direction < 0 ? "Lower" : "Raise"} ${name}`}
                disabled={state === "off"}
                aria-disabled={draft.blocked || (typed !== null && (direction < 0 ? typed <= (min ?? -Infinity) : typed >= (max ?? Infinity))) || undefined}
                className="bg-popover aria-disabled:opacity-40"
                onClick={() => press(direction)}
              >
                {direction < 0 ? <MinusIcon /> : <PlusIcon />}
              </Button>
            ))}
          </div>
        )
      }
      note={
        <ControlNotes
          id={id}
          draft={draft}
          sending={`${draft.sending}${unit ? ` ${unit}` : ""}`}
          foot={<ControlFoot name={name} now={withUnit(value, unit)} draft={draft} />}
          note={note ?? (words && state !== "view" ? <ControlNote>{words}</ControlNote> : null)}
          waiting={state === "waiting"}
        />
      }
    >
      {children}
    </ControlTile>
  )
}

/** Half the grip and the space beside it, so the grip stays on the bar at either end. */
const GRIP = 7
const along = (share: number, extra = 0) => `calc(${GRIP + extra}px + ${share} * (100% - ${GRIP * 2}px))`

/**
 * A number on a bar one can grab. Letting go takes it, as does typing the value and Set.
 * Keys move the choice and wait for Enter, so a held key sends one value, not twenty.
 */
export function SliderControl({
  name,
  nameHidden,
  value,
  target = null,
  unit,
  integer,
  min,
  max,
  step,
  state = "ready",
  onSet,
  onDirty,
  live,
  error,
  note,
  children,
  className,
}: NumericProps & {
  /** What was asked for and is not reported yet: a mark on the bar where the value is going. */
  target?: number | null
  min: number
  max: number
  step?: number
}) {
  const id = React.useId()
  const range = { min, max, step }
  const draft = useControlDraft({ text: value === null ? "" : controlNumber(value), live, error, inert: state !== "ready", onSet, onDirty })
  const [dragging, setDragging] = React.useState(false)
  const none = value === null && state !== "ready"
  const quiet = state === "off" && !none
  const typed = Number(draft.shown)
  const shown = draft.shown.trim() !== "" && Number.isFinite(typed) ? typed : null
  const stop = () => {
    setDragging(false)
    draft.discard()
  }
  const drag = useDragSurface({
    inset: GRIP,
    disabled: draft.blocked,
    onDrag: ({ x }) => {
      setDragging(true)
      draft.pick(controlNumber(barValue(x, range)))
    },
    onDrop: ({ x }) => {
      setDragging(false)
      if (live) return
      const chosen = controlNumber(barValue(x, range))
      if (value !== null && chosen === controlNumber(value)) draft.discard()
      else void draft.commit(chosen)
    },
    onCancel: stop,
  })
  const share = shown === null ? null : barShare(shown, range)
  const aim = draft.sending !== null ? Number(draft.sending) : state === "waiting" ? target : null
  return (
    <ControlTile
      name={name}
      nameHidden={nameHidden}
      className={className}
      value={
        state === "view" || none ? (
          <ControlValue unit={value === null ? null : unit}>{value === null ? "–" : controlNumber(value)}</ControlValue>
        ) : (
          <NumberValue {...{ name, value, unit, range, integer, draft, quiet, live }} describedBy={draft.error ? id : undefined} />
        )
      }
      action={
        dragging && !live && value !== null ? (
          <span className="shrink-0 self-end pb-0.5 text-meta text-muted-foreground">{withUnit(value, unit)}</span>
        ) : null
      }
      bar={
        state === "view" ? null : none ? (
          <div aria-hidden className={cn(BAR, "border-[1.5px] border-dashed border-input")} />
        ) : (
          <div
            data-slot="control-bar"
            {...drag.handlers}
            className={cn(
              BAR,
              "tap-target relative touch-pan-y select-none",
              draft.blocked ? "cursor-default" : "cursor-ew-resize",
              quiet && "opacity-50",
            )}
          >
            <div className="absolute inset-0 overflow-hidden rounded-box bg-widget-track">
              {share !== null && share > 0 && <span className="absolute inset-y-0 left-0 bg-control-fill" style={{ width: along(share, GRIP) }} />}
              {aim !== null && (
                <span
                  data-slot="control-target"
                  className="absolute inset-y-0 -translate-x-1/2 border-l-2 border-dashed border-info"
                  style={{ left: along(barShare(aim, range)) }}
                />
              )}
              {share !== null && (
                <span className="absolute inset-y-[7px] w-1 -translate-x-1/2 rounded-full bg-primary" style={{ left: along(share) }} />
              )}
            </div>
            <input
              type="range"
              aria-label={name}
              aria-valuetext={shown === null ? "No value" : `${controlNumber(shown)}${unit ? ` ${unit}` : ""}`}
              aria-describedby={draft.error ? id : undefined}
              aria-disabled={draft.blocked || undefined}
              disabled={state === "off"}
              min={min}
              max={max}
              step={barStep(range)}
              value={shown ?? min}
              className="peer pointer-events-none absolute inset-0 size-full opacity-0"
              onChange={(event) => {
                if (!draft.blocked) draft.pick(controlNumber(Number(event.target.value)))
              }}
              onKeyDown={(event) => {
                if (event.key === "Enter" && !live) {
                  event.preventDefault()
                  void draft.commit()
                } else if (event.key === "Escape" && (dragging || draft.dirty)) {
                  event.preventDefault()
                  event.stopPropagation()
                  drag.cancel()
                  stop()
                }
              }}
            />
            <span aria-hidden className="pointer-events-none absolute inset-0 rounded-box peer-focus-visible:ring-3 peer-focus-visible:ring-ring/50" />
          </div>
        )
      }
      note={
        <ControlNotes
          id={id}
          draft={draft}
          sending={`${draft.sending}${unit ? ` ${unit}` : ""}`}
          foot={
            dragging ? (
              <ControlNote>Sent when you let go</ControlNote>
            ) : (
              <ControlFoot name={name} now={withUnit(value, unit)} draft={draft} />
            )
          }
          note={note}
          waiting={state === "waiting"}
        />
      }
    >
      {children}
    </ControlTile>
  )
}

export type ControlOption = { value: string; label: string }

const optionLabel = (options: ControlOption[], value: string | null) =>
  value === null ? "–" : (options.find((option) => option.value === value)?.label ?? value)

/** One of a few, side by side: the chosen segment is the value. Taken at once. */
export function ChoiceControl({
  name,
  nameHidden,
  value,
  target = null,
  options,
  state = "ready",
  onSet,
  onDirty,
  live,
  error,
  note,
  children,
  className,
}: ControlProps & {
  value: string | null
  /** What was asked for and is not reported yet: that segment is outlined. */
  target?: string | null
  options: ControlOption[]
}) {
  const id = React.useId()
  const draft = useControlDraft({ text: value ?? "", live, error, inert: state !== "ready", onSet, onDirty })
  return (
    <ControlTile
      name={name}
      nameHidden={nameHidden}
      className={className}
      value={
        // A value none of the segments is, such as a mode the profile does not list, is said in words.
        state === "view" || (value !== null && !options.some((option) => option.value === value)) ? (
          <ControlValue word quiet={state === "off"}>
            {optionLabel(options, value)}
          </ControlValue>
        ) : null
      }
      bar={
        state === "view" ? null : (
          <SegmentedControl
            wrap
            aria-label={name}
            aria-describedby={draft.error ? id : undefined}
            value={value ?? ""}
            disabled={state === "off"}
            onValueChange={(next) => {
              if (next !== value) void draft.commit(next)
            }}
            className="min-h-[2.25rem] w-full bg-widget-track shadow-none"
          >
            {options.map((option) => (
              <SegmentedControlItem
                key={option.value}
                value={option.value}
                aria-disabled={draft.blocked || undefined}
                className={cn(
                  "h-auto min-h-[2rem] flex-1 basis-auto text-sm",
                  (draft.sending ?? (state === "waiting" ? target : null)) === option.value && "text-info shadow-[inset_0_0_0_1.5px_var(--info)]",
                )}
              >
                {option.label}
              </SegmentedControlItem>
            ))}
          </SegmentedControl>
        )
      }
      note={<ControlNotes id={id} draft={draft} sending={optionLabel(options, draft.sending)} note={note} waiting={state === "waiting"} />}
    >
      {children}
    </ControlTile>
  )
}

/** One of many, on a bar that opens a list with search. Taken at once. */
export function ListControl({
  name,
  nameHidden,
  value,
  options,
  state = "ready",
  onSet,
  onDirty,
  live,
  error,
  note,
  children,
  className,
}: ControlProps & { value: string | null; options: ControlOption[] }) {
  const id = React.useId()
  const [search, setSearch] = React.useState("")
  const draft = useControlDraft({ text: value ?? "", live, error, inert: state !== "ready", onSet, onDirty })
  return (
    <ControlTile
      name={name}
      nameHidden={nameHidden}
      className={className}
      value={state === "view" ? <ControlValue word>{optionLabel(options, value)}</ControlValue> : null}
      bar={
        state === "view" ? null : (
          <SearchableSelect
            label={name}
            labelHidden
            value={value ?? ""}
            selectedLabel={value === null ? (state === "ready" ? undefined : "–") : optionLabel(options, value)}
            disabled={draft.blocked}
            search={search}
            onSearchChange={setSearch}
            options={options.filter((option) => option.label.toLowerCase().includes(search.toLowerCase()))}
            onChange={(next) => void draft.commit(next)}
            className={cn(
              // The field of the kit, drawn as a bar of this family.
              "gap-0 [&_[data-slot=picker-addon]]:border-l-0 [&_[data-slot=searchable-select-trigger]]:h-[2.25rem]! [&_[data-slot=searchable-select-trigger]]:rounded-box [&_[data-slot=searchable-select-trigger]]:border-transparent [&_[data-slot=searchable-select-trigger]]:bg-widget-track [&_[data-slot=searchable-select-trigger]]:font-medium [&_[data-slot=searchable-select-trigger]]:shadow-none",
              // On its way: the value reads as ever, and nothing opens.
              draft.blocked && state !== "off" && "[&_[data-slot=picker-addon]]:invisible [&_[data-slot=searchable-select-trigger]]:opacity-100",
            )}
          />
        )
      }
      note={<ControlNotes id={id} draft={draft} sending={optionLabel(options, draft.sending)} note={note} waiting={state === "waiting"} />}
    >
      {children}
    </ControlTile>
  )
}

/** Words, typed on a bar. Nothing is taken until Set or Enter. */
export function TextControl({
  name,
  nameHidden,
  value,
  state = "ready",
  onSet,
  onDirty,
  live,
  error,
  note,
  children,
  className,
}: ControlProps & { value: string | null }) {
  const id = React.useId()
  const draft = useControlDraft({ text: value ?? "", live, error, inert: state !== "ready", onSet, onDirty })
  const none = value === null && state !== "ready"
  return (
    <ControlTile
      name={name}
      nameHidden={nameHidden}
      className={className}
      value={state === "view" ? <ControlValue word>{value || "–"}</ControlValue> : null}
      bar={
        state === "view" ? null : (
          <div className={cn("relative", state === "off" && !none && "opacity-50")}>
            <input
              type="text"
              aria-label={name}
              aria-describedby={draft.error ? id : undefined}
              aria-invalid={Boolean(draft.error) || undefined}
              aria-disabled={draft.blocked || undefined}
              readOnly={draft.blocked}
              value={draft.shown}
              placeholder={state === "ready" ? "Type a value" : "–"}
              onChange={(event) => draft.edit(event.target.value)}
              onBlur={() => {
                if (live) draft.discard()
              }}
              onKeyDown={(event) => {
                if (event.key === "Enter" && !live) {
                  event.preventDefault()
                  void draft.commit()
                } else if (event.key === "Escape" && draft.dirty) {
                  event.preventDefault()
                  event.stopPropagation()
                  draft.discard()
                }
              }}
              className={cn(
                BAR,
                "peer min-w-0 truncate border border-transparent bg-widget-track px-2.5 text-base font-medium transition-colors outline-none placeholder:text-muted-foreground md:text-sm",
                !draft.blocked && "pr-9 focus:border-ring focus:bg-input-fill focus:pr-2.5 focus-visible:ring-3 focus-visible:ring-ring/50",
                draft.dirty && "border-ring bg-input-fill",
              )}
            />
            {!draft.blocked && (
              <PencilIcon aria-hidden className="pointer-events-none absolute top-1/2 right-2.5 size-4 -translate-y-1/2 text-muted-foreground peer-focus:hidden" />
            )}
          </div>
        )
      }
      note={
        <ControlNotes id={id} draft={draft} sending={`“${draft.sending}”`} foot={<ControlFoot name={name} draft={draft} />} note={note} waiting={state === "waiting"} />
      }
    >
      {children}
    </ControlTile>
  )
}
