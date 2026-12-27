import * as React from "react"
import { LoaderCircleIcon } from "lucide-react"

import { Button } from "@iot-os/ui/components/button"
import { ColorMark } from "@iot-os/ui/components/color-mark"
import type { ControlDraft } from "@iot-os/ui/hooks/use-control-draft"
import { cn } from "@iot-os/ui/lib/utils"

/**
 * Whether a control can be used now. `ready` can be; `waiting` has a change on its way to
 * the device, and also stands still in an editor's preview; `off` cannot send, such as
 * while the device is offline; `view` belongs to a person who may only look, so it shows
 * the value and nothing to touch.
 */
export type ControlState = "ready" | "waiting" | "off" | "view"

/** What every control takes, whatever it sets. */
export type ControlProps = {
  name: string
  /** The name is for screen readers only, where a label beside the control already says it. */
  nameHidden?: boolean
  state?: ControlState
  /**
   * What was chosen, as text; the caller reads and checks it. The words of an error it
   * throws are said under the control and the choice is kept.
   */
  onSet?: (text: string) => void | Promise<void>
  onDirty?: (dirty: boolean) => void
  /** Hand over every change at once, inside a form that saves on its own. */
  live?: boolean
  /** What such a form says is wrong with the value it keeps. */
  error?: string
  /** The line under the control, a `ControlNote`: waiting, failed, no reading yet. */
  note?: React.ReactNode
  /** More about this control, under a hairline: an override, a question. */
  children?: React.ReactNode
  className?: string
}

/**
 * The tile of one device control: a quiet name, the value once, one thing to touch, and a
 * line that speaks only when there is something to say. It is a Stat one can press, so
 * controls and readings sit side by side on a dashboard.
 */
export function ControlTile({
  name,
  nameHidden,
  value,
  action,
  bar,
  note,
  children,
  className,
  ...props
}: Omit<React.ComponentProps<"div">, "children"> & {
  name: string
  nameHidden?: boolean
  /** The value as a headline, a `ControlValue`; a bar that holds the value has none. */
  value?: React.ReactNode
  /** The switch or the stepper, beside the name and the value. */
  action?: React.ReactNode
  /** The bar across the tile. */
  bar?: React.ReactNode
  note?: React.ReactNode
  children?: React.ReactNode
}) {
  return (
    <div
      {...props}
      data-slot="control-tile"
      className={cn(
        "@container relative flex min-w-0 flex-col rounded-[calc(var(--widget-radius)*0.6)] border border-border/70 bg-sunken px-2.5 pt-2 pb-2.5",
        className,
      )}
    >
      {/* In a sliver of a tile the switch or stepper goes under the value, so no figure is ever cut. */}
      <div className="flex min-w-0 flex-col gap-x-2.5 gap-y-1.5 @[10.5rem]:flex-row @[10.5rem]:items-center @[10.5rem]:justify-between">
        <div className="flex min-w-0 flex-col gap-0.5 @[10.5rem]:flex-1">
          <span className={cn("text-meta wrap-anywhere text-muted-foreground", nameHidden && "sr-only")}>{name}</span>
          {value}
        </div>
        {action}
      </div>
      {bar && <div className={cn((value || !nameHidden) && "mt-1")}>{bar}</div>}
      {note}
      {children && <div className="mt-2.5 flex flex-col gap-2 border-t pt-2.5 text-sm">{children}</div>}
    </div>
  )
}

const VALUE = "min-w-0 leading-[1.15] font-medium tabular-nums"
/** A headline as large as a Stat's: numbers in the figure face, words a little smaller. */
const valueSize = (word: boolean) => ({ fontSize: word ? "1.375rem" : "1.5rem" })

/** The value as a headline. A dash stands for no reading. */
export function ControlValue({
  word = false,
  unit,
  quiet = false,
  className,
  children,
}: {
  word?: boolean
  unit?: string | null
  /** The last value of a device that is not there. */
  quiet?: boolean
  className?: string
  children: React.ReactNode
}) {
  return (
    <span
      data-slot="control-value"
      className={cn(
        VALUE,
        word ? "font-sans tracking-tight wrap-anywhere" : "font-mono",
        quiet ? "text-muted-foreground" : "text-foreground",
        className,
      )}
      style={valueSize(word)}
    >
      {children}
      {unit && <ControlUnit>{unit}</ControlUnit>}
    </span>
  )
}

function ControlUnit({ children }: { children: React.ReactNode }) {
  return (
    <span className="ml-[0.14em] shrink-0 font-sans text-meta font-normal tracking-normal text-muted-foreground">{children}</span>
  )
}

/** The headline of a number that can be typed over in place. */
export function ControlInput({
  value,
  unit,
  quiet = false,
  invalid = false,
  inert = false,
  editing = false,
  ...props
}: Omit<React.ComponentProps<"input">, "value"> & {
  value: string
  unit?: string | null
  quiet?: boolean
  invalid?: boolean
  inert?: boolean
  editing?: boolean
}) {
  return (
    <label className={cn("tap-target flex w-fit max-w-full items-baseline", inert ? "cursor-default" : "cursor-text")} style={valueSize(false)}>
      <input
        type="text"
        autoComplete="off"
        spellCheck={false}
        data-slot="control-value"
        value={value}
        placeholder="–"
        readOnly={inert}
        aria-disabled={inert || undefined}
        aria-invalid={invalid || undefined}
        className={cn(
          VALUE,
          "bg-transparent p-0 font-mono outline-none placeholder:text-foreground placeholder:opacity-100",
          quiet ? "text-muted-foreground" : "text-foreground",
          // The line under a number that is being changed: the only sign it is a field.
          editing ? "shadow-[0_2px_0_0_var(--primary)]" : !inert && "hover:shadow-[0_1px_0_0_var(--input)] focus-visible:shadow-[0_2px_0_0_var(--primary)]",
          invalid && "shadow-[0_2px_0_0_var(--destructive)] focus-visible:shadow-[0_2px_0_0_var(--destructive)]",
        )}
        style={{ width: `${Math.max(value.length, 1)}ch` }}
        {...props}
      />
      {unit && <ControlUnit>{unit}</ControlUnit>}
    </label>
  )
}

const marks = { failed: "bg-destructive", warning: "bg-warning" }

/** The line under a control. Waiting turns, a failure and a warning have their colour as a mark, and the words stay plain. */
export function ControlNote({
  tone = "quiet",
  className,
  children,
  ...props
}: React.ComponentProps<"div"> & { tone?: "quiet" | "waiting" | "failed" | "warning" }) {
  return (
    <div
      data-slot="control-note"
      data-tone={tone}
      role={tone === "failed" ? "alert" : tone === "quiet" ? undefined : "status"}
      className={cn("mt-1.5 flex items-start gap-1.5 text-meta", tone === "quiet" ? "text-muted-foreground" : "text-foreground", className)}
      {...props}
    >
      {tone === "waiting" && <LoaderCircleIcon aria-hidden className="mt-0.5 size-3 shrink-0 animate-spin text-info" />}
      {(tone === "failed" || tone === "warning") && <ColorMark className={cn("mt-1 size-2", marks[tone])} />}
      <span className="min-w-0 wrap-anywhere">{children}</span>
    </div>
  )
}

/** What the value is now, Cancel and Set: shown while a choice is not sent yet. */
export function ControlFoot({
  name,
  now,
  draft,
  onSet = () => void draft.commit(),
  onCancel = draft.discard,
  className,
}: {
  name: string
  /** "Now 21.5 °C", beside the choice that replaces it. */
  now?: React.ReactNode
  draft: ControlDraft
  onSet?: () => void
  onCancel?: () => void
  className?: string
}) {
  return (
    <div data-slot="control-foot" className={cn("mt-2 flex items-center gap-1 max-md:gap-2", className)}>
      <span className="mr-auto min-w-0 truncate text-meta text-muted-foreground">{now}</span>
      <Button type="button" variant="ghost" size="sm" aria-label={`Cancel ${name}`} onClick={onCancel}>
        Cancel
      </Button>
      <Button type="button" size="sm" aria-label={`Set ${name}`} disabled={draft.blocked} onClick={onSet}>
        Set
      </Button>
    </div>
  )
}

/**
 * What stands under every control, in one order: the choice being sent, the words of one
 * that was not taken, Cancel and Set while there is a choice, else the caller's line.
 */
export function ControlNotes({
  id,
  draft,
  sending,
  foot,
  note,
  waiting,
}: {
  /** Names the error for the control's `aria-describedby`. */
  id: string
  draft: ControlDraft
  /** The words of the value being sent. */
  sending?: React.ReactNode
  foot?: React.ReactNode
  note?: React.ReactNode
  /** A change is on its way already, so the choice has to wait and the line says why. */
  waiting?: boolean
}) {
  if (draft.sending !== null) return <ControlNote tone="waiting">Setting to {sending ?? draft.sending}…</ControlNote>
  return (
    <>
      {draft.error && (
        <ControlNote tone="failed" id={id}>
          {draft.error}
        </ControlNote>
      )}
      {draft.dirty && foot}
      {(waiting || (!draft.dirty && !draft.error)) && note}
    </>
  )
}
