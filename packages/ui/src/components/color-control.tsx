import * as React from "react"
import { PipetteIcon } from "lucide-react"

import { Button } from "@iot-os/ui/components/button"
import { ColorMark } from "@iot-os/ui/components/color-mark"
import { ControlFoot, ControlNote, ControlNotes, ControlTile, ControlValue, type ControlProps } from "@iot-os/ui/components/control-tile"
import { Popover, PopoverAnchor, PopoverContent } from "@iot-os/ui/components/popover"
import { Sheet, SheetContent, SheetDescription, SheetTitle } from "@iot-os/ui/components/sheet"
import { useControlDraft } from "@iot-os/ui/hooks/use-control-draft"
import { useDragSurface } from "@iot-os/ui/hooks/use-drag-surface"
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile"
import { colorName, hexToHsv, hsvToHex, inkOn, normalizeHex, type Hsv } from "@iot-os/ui/lib/color"
import { cn } from "@iot-os/ui/lib/utils"

/** One tap away: the two whites of a lamp, then the colours people name. Data, not theme. */
const SWATCHES = [
  { label: "Warm white", value: "#FFD6A1" },
  { label: "White", value: "#FFFFFF" },
  { label: "Red", value: "#FF3B30" },
  { label: "Orange", value: "#E8710A" },
  { label: "Yellow", value: "#FFCC00" },
  { label: "Green", value: "#34C759" },
  { label: "Teal", value: "#1D9E9E" },
  { label: "Blue", value: "#2F80ED" },
  { label: "Purple", value: "#8E5CF6" },
  { label: "Pink", value: "#E0559A" },
]

/** Where the picker opens when there is no colour yet: a clear blue, so the area is not grey. */
const START: Hsv = { h: 214, s: 0, v: 1 }

/** The one bar of a colour: filled with it, its code written on it. */
const BAR =
  "flex h-[2.25rem] w-full min-w-0 items-center justify-between gap-2 rounded-box px-2.5 font-mono text-sm font-medium shadow-[inset_0_0_0_1px_color-mix(in_srgb,var(--foreground)_22%,transparent)]"
const RING = "outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
const painted = (hex: string): React.CSSProperties => ({ backgroundColor: hex, color: inkOn(hex) })

/** A grip that reads on any colour: white, between two dark hairlines. */
const GRIP: React.CSSProperties = {
  borderColor: "#fff",
  boxShadow: "0 0 0 1px rgb(0 0 0 / 55%), inset 0 0 0 1px rgb(0 0 0 / 35%)",
}
const HIDDEN_RANGE = "peer pointer-events-none absolute inset-0 size-full opacity-0"
const HUE_INSET = 5

/**
 * The picker itself: the bar, now a field for the code, with every colour under it and a
 * few to pick with one tap. It holds no colour of its own; `text` is what was typed or
 * picked, and `onChange` hands over the next one.
 */
export function ColorSurface({
  name,
  text,
  onChange,
  onEnter,
  invalid = false,
  describedBy,
  children,
  className,
}: {
  name: string
  text: string
  /** `typed` while it is being written, when it may not be a colour yet. */
  onChange: (text: string, typed: boolean) => void
  /** Enter in the code, or on a slider. */
  onEnter?: () => void
  invalid?: boolean
  describedBy?: string
  /** Said between the bar and the colours, such as why a code was not taken. */
  children?: React.ReactNode
  className?: string
}) {
  const whole = normalizeHex(text)
  const [hsv, setHsv] = React.useState<Hsv>(() => (whole && hexToHsv(whole)) || START)
  // A typed code moves the grips. Our own colour coming back does not: a grey has no hue, and
  // the one chosen before must not jump to red.
  if (whole && whole !== hsvToHex(hsv)) setHsv(hexToHsv(whole)!)
  const hex = hsvToHex(hsv)
  const chosen = whole !== null
  const pick = (next: Hsv) => {
    setHsv(next)
    onChange(hsvToHex(next), false)
  }
  const area = useDragSurface({ onDrag: ({ x, y }) => pick({ ...hsv, s: x, v: 1 - y }) })
  // The two ends of the strip are the same red; the right one is a step short, so it stays there.
  const hue = useDragSurface({ inset: HUE_INSET, onDrag: ({ x }) => pick(vivid({ ...hsv, h: Math.min(359, x * 360) })) })
  const nudge = (event: React.KeyboardEvent<HTMLInputElement>) => {
    const by = event.shiftKey ? 0.1 : 0.01
    const move = { ArrowLeft: [-by, 0], ArrowRight: [by, 0], ArrowUp: [0, by], ArrowDown: [0, -by] }[event.key]
    if (event.key === "Enter") {
      event.preventDefault()
      onEnter?.()
    }
    if (!move) return
    event.preventDefault()
    const inside = (value: number) => Math.max(0, Math.min(1, value))
    pick({ ...hsv, s: inside(hsv.s + move[0]), v: inside(hsv.v + move[1]) })
  }
  const spoken = colorName(hsv)
  return (
    <div data-slot="color-surface" className={cn("flex flex-col gap-2.5", className)}>
      <input
        type="text"
        aria-label={`${name}, as a code`}
        aria-invalid={invalid || undefined}
        aria-describedby={describedBy}
        autoComplete="off"
        autoCapitalize="characters"
        spellCheck={false}
        maxLength={7}
        placeholder="#RRGGBB"
        value={text}
        onChange={(event) => onChange(event.target.value, true)}
        onFocus={(event) => event.target.select()}
        onKeyDown={(event) => {
          if (event.key !== "Enter") return
          event.preventDefault()
          onEnter?.()
        }}
        className={cn(
          BAR,
          RING,
          "text-base placeholder:text-current placeholder:opacity-80 aria-invalid:ring-3 aria-invalid:ring-destructive/40 md:text-sm",
          !chosen && !text && "state-hatched text-foreground",
        )}
        style={chosen || text ? painted(hex) : undefined}
      />
      {children}
      <div
        {...area.handlers}
        data-slot="color-area"
        className="relative h-[9.25rem] cursor-crosshair touch-none rounded-box select-none max-md:h-[min(13rem,26dvh)]"
        style={{ background: `linear-gradient(to top, #000, transparent), linear-gradient(to right, #fff, hsl(${hsv.h} 100% 50%))` }}
      >
        {(["Saturation", "Brightness"] as const).map((label) => {
          const share = label === "Saturation" ? hsv.s : hsv.v
          return (
            <input
              key={label}
              type="range"
              aria-label={label}
              aria-valuetext={`${Math.round(share * 100)} %, ${spoken}`}
              min={0}
              max={100}
              value={Math.round(share * 100)}
              className={HIDDEN_RANGE}
              onKeyDown={nudge}
              onChange={(event) => pick({ ...hsv, [label === "Saturation" ? "s" : "v"]: Number(event.target.value) / 100 })}
            />
          )
        })}
        <span
          aria-hidden
          className="pointer-events-none absolute size-[24px] -translate-1/2 rounded-full border-[3px] peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-ring"
          style={{ ...GRIP, left: `${hsv.s * 100}%`, top: `${(1 - hsv.v) * 100}%`, backgroundColor: hex }}
        />
      </div>
      <div
        {...hue.handlers}
        data-slot="color-hue"
        className="tap-target relative h-[1.5rem] cursor-ew-resize touch-none rounded-box select-none"
        style={{ background: "linear-gradient(to right, #f00, #ff0 16.67%, #0f0 33.33%, #0ff 50%, #00f 66.67%, #f0f 83.33%, #f00)" }}
      >
        <input
          type="range"
          aria-label="Hue"
          aria-valuetext={`${Math.round(hsv.h)}°, ${colorName({ h: hsv.h, s: 1, v: 1 })}`}
          min={0}
          max={359}
          value={Math.round(hsv.h)}
          className={HIDDEN_RANGE}
          onKeyDown={(event) => {
            if (event.key !== "Enter") return
            event.preventDefault()
            onEnter?.()
          }}
          onChange={(event) => pick(vivid({ ...hsv, h: Number(event.target.value) }))}
        />
        <span
          aria-hidden
          className="pointer-events-none absolute -inset-y-[2px] w-[10px] -translate-x-1/2 rounded-sm border-[3px] peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-ring"
          style={{
            ...GRIP,
            left: `calc(${HUE_INSET}px + ${hsv.h / 360} * (100% - ${HUE_INSET * 2}px))`,
            backgroundColor: `hsl(${hsv.h} 100% 50%)`,
          }}
        />
      </div>
      <div role="group" aria-label="Colours" className="grid grid-cols-5 gap-1.5 max-md:gap-2">
        {SWATCHES.map((swatch) => (
          <button
            key={swatch.value}
            type="button"
            aria-label={swatch.label}
            aria-pressed={whole === swatch.value}
            onClick={() => onChange(swatch.value, false)}
            className={cn(
              "tap-target h-[1.75rem] rounded-md shadow-[inset_0_0_0_1px_color-mix(in_srgb,var(--foreground)_20%,transparent)] max-md:h-9",
              whole === swatch.value ? "outline-2 outline-offset-2 outline-foreground focus-visible:ring-6 focus-visible:ring-ring/50" : RING,
            )}
            style={{ backgroundColor: swatch.value }}
          />
        ))}
      </div>
    </div>
  )
}

/** Turning the hue of a white, grey or black shows a colour, or the strip would seem dead. */
const vivid = (hsv: Hsv): Hsv => ({ ...hsv, s: hsv.s < 0.02 ? 1 : hsv.s, v: hsv.v < 0.02 ? 1 : hsv.v })

/** "Now" and the colour it is, beside the choice that replaces it. */
const nowIs = (value: string | null) =>
  value === null ? null : (
    <span className="inline-flex items-center gap-1.5">
      Now <ColorMark color={value} /> <span className="font-mono">{value}</span>
    </span>
  )

/**
 * A colour. One bar is the colour, its code and the way to change it; pressing it opens
 * the tile into a picker whose first line is that same bar, so nothing is shown twice.
 * Phones get the picker as a sheet at the bottom. Nothing is taken until Set or Enter.
 */
export function ColorControl({
  name,
  nameHidden,
  value,
  state = "ready",
  onSet,
  onDirty,
  live = false,
  error,
  note,
  children,
  className,
}: ControlProps & {
  /** `#RRGGBB`, or null when the device has reported none. */
  value: string | null
}) {
  const id = React.useId()
  const phone = useIsMobile()
  const tile = React.useRef<HTMLDivElement>(null)
  const bar = React.useRef<HTMLButtonElement>(null)
  const [open, setOpen] = React.useState(false)
  const [height, setHeight] = React.useState(0)
  const hex = value === null ? null : normalizeHex(value)
  const draft = useControlDraft({ text: value ?? "", live, error, inert: state !== "ready", onSet, onDirty })
  const none = value === null && state !== "ready"
  const change = (next: boolean) => {
    if (next) setHeight(tile.current?.offsetHeight ?? 0)
    else draft.discard()
    setOpen(next)
  }
  const take = async () => {
    if (live) return change(false)
    const text = draft.shown
    if (await draft.commit(normalizeHex(text) ?? text)) setOpen(false)
  }
  // Back to the bar, unless the person has moved on to something else already.
  const back = (event: Event) => {
    if (document.activeElement && document.activeElement !== document.body) return
    event.preventDefault()
    bar.current?.focus()
  }
  const surface = (
    <ColorSurface
      name={name}
      text={draft.draft ?? value ?? ""}
      invalid={Boolean(draft.error)}
      describedBy={draft.error ? `${id}-open` : undefined}
      onChange={(text, typed) => (typed ? draft.edit(normalizeHex(text) ?? text) : draft.pick(text))}
      onEnter={() => void take()}
    >
      {draft.error && (
        <ControlNote tone="failed" id={`${id}-open`} className="-mt-1">
          {draft.error}
        </ControlNote>
      )}
    </ColorSurface>
  )
  const foot = live ? (
    <div className="mt-2.5 flex justify-end">
      <Button type="button" size="sm" className="max-md:flex-1" onClick={() => change(false)}>
        Done
      </Button>
    </div>
  ) : (
    <ControlFoot
      name={name}
      // The bar says it until another colour is chosen.
      now={draft.draft !== null && draft.draft !== hex ? nowIs(hex) : null}
      draft={draft}
      className="mt-2.5 max-md:[&_[data-variant=default]]:flex-1"
      onSet={() => void take()}
      onCancel={() => change(false)}
    />
  )
  const words = hex === null ? (value ? value : "Choose a colour") : hex
  return (
    <Popover open={open && !phone} onOpenChange={change}>
      <PopoverAnchor asChild>
        <ControlTile
          ref={tile}
          name={name}
          nameHidden={nameHidden}
          className={className}
          value={state === "view" && value !== null && !hex ? <ControlValue word>{value}</ControlValue> : null}
          bar={
            none ? (
              <div aria-hidden className={cn(BAR, "state-hatched opacity-60")} />
            ) : state === "view" && !hex ? null : state === "view" ? (
              <div className={BAR} style={painted(hex!)}>
                <span className="truncate">{hex}</span>
              </div>
            ) : (
              <button
                ref={bar}
                type="button"
                aria-haspopup="dialog"
                aria-expanded={open}
                aria-label={hex ? `${name}: ${hex}, ${colorName(hexToHsv(hex)!)}` : `${name}: ${words}`}
                aria-disabled={draft.blocked || undefined}
                onClick={() => {
                  if (!draft.blocked) change(true)
                }}
                className={cn(
                  "tap-target",
                  BAR,
                  RING,
                  !hex && "bg-widget-track font-sans text-muted-foreground",
                  draft.blocked ? "cursor-default" : "cursor-pointer",
                  // The open picker has this bar now; on a wide tile it would stand beside it.
                  open && !phone && "opacity-0",
                )}
                style={hex ? painted(hex) : undefined}
              >
                <span className="truncate">{words}</span>
                {!draft.blocked && <PipetteIcon aria-hidden className="size-4 shrink-0" />}
              </button>
            )
          }
          note={
            <ControlNotes
              id={id}
              draft={open ? { ...draft, dirty: false, error: "" } : draft}
              sending={<ColorWords hex={draft.sending} />}
              note={note}
              waiting={state === "waiting"}
            />
          }
        >
          {children}
        </ControlTile>
      </PopoverAnchor>
      <PopoverContent
        aria-label={name}
        align="start"
        // Over the tile, from its own top edge: the tile opens, and its bar stays where it was.
        sideOffset={-height}
        collisionPadding={8}
        onCloseAutoFocus={back}
        className="w-[clamp(16.5rem,var(--radix-popover-trigger-width),28rem)] gap-0 rounded-[calc(var(--widget-radius)*0.6)] pt-2"
      >
        <span className="mb-1 text-meta text-muted-foreground">{name}</span>
        {surface}
        {foot}
      </PopoverContent>
      <Sheet open={open && phone} onOpenChange={change}>
        <SheetContent
          side="bottom"
          showCloseButton={false}
          className="max-h-[92dvh] gap-0 overflow-y-auto rounded-t-panel px-4 pt-3.5 pb-6"
          // Focus in the code would open the keyboard over the colours.
          onOpenAutoFocus={(event) => {
            event.preventDefault()
            ;(event.currentTarget as HTMLElement | null)?.focus()
          }}
          onCloseAutoFocus={back}
        >
          <SheetTitle className="mb-2.5 text-heading">{name}</SheetTitle>
          <SheetDescription className="sr-only">
            {live ? "Every change is kept." : "Pick a colour, then Set it."}
          </SheetDescription>
          {surface}
          {foot}
        </SheetContent>
      </Sheet>
    </Popover>
  )
}

/** A colour in a sentence: its mark, then its code. */
export function ColorWords({ hex }: { hex: string | null }) {
  if (!hex) return null
  return (
    <span className="inline-flex items-center gap-1 align-bottom whitespace-nowrap">
      <ColorMark color={normalizeHex(hex) ?? undefined} />
      <span className="font-mono">{hex}</span>
    </span>
  )
}
