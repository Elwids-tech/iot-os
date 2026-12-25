import * as React from "react"
import { PipetteIcon } from "lucide-react"

import { Button, buttonVariants } from "@iot-os/ui/components/button"
import { ColorMark } from "@iot-os/ui/components/color-mark"
import { Input } from "@iot-os/ui/components/input"
import { Popover, PopoverContent, PopoverTrigger } from "@iot-os/ui/components/popover"
import { cn } from "@iot-os/ui/lib/utils"

/** The colours offered beside the presets. Data, not theme: what is picked is saved. */
const SWATCHES = [
  { label: "Red", value: "#e24b4a" },
  { label: "Orange", value: "#e8710a" },
  { label: "Yellow", value: "#d9a70f" },
  { label: "Green", value: "#639922" },
  { label: "Teal", value: "#1d9e75" },
  { label: "Sky", value: "#378add" },
  { label: "Blue", value: "#2563b8" },
  { label: "Purple", value: "#7f77dd" },
  { label: "Pink", value: "#d4537e" },
  { label: "Grey", value: "#878787" },
]

const HEX = /^#?([0-9a-f]{6})$/i

/**
 * A colour key that opens a choice of colours: named presets first, then swatches, a
 * hex field and the system's picker. It only reports what was chosen.
 */
export function ColorPicker({
  label,
  color,
  value,
  presets = [],
  preset,
  onPreset,
  onColor,
  disabled,
  className,
}: {
  /** What the colour is for, the button's name. */
  label: string
  /** The CSS colour the key shows, a theme colour perhaps. */
  color: string
  /** The six digit colour it stands for, which the fields start from. */
  value: string
  presets?: { value: string; label: string; color: string }[]
  /** The preset in use, if one is. */
  preset?: string
  onPreset?: (preset: string) => void
  onColor: (hex: string) => void
  disabled?: boolean
  className?: string
}) {
  const [open, setOpen] = React.useState(false)
  const [typed, setTyped] = React.useState<string | null>(null)

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setTyped(null)
        setOpen(next)
      }}
    >
      <PopoverTrigger asChild>
        <Button type="button" size="icon-sm" variant="outline" aria-label={label} disabled={disabled} className={className}>
          <ColorMark className="size-4" color={color} />
        </Button>
      </PopoverTrigger>
      <PopoverContent align="start" aria-label={label} className="w-60">
        {presets.length > 0 && (
          <div role="group" aria-label="Presets" className="flex flex-col">
            {presets.map((item) => (
              <Button
                key={item.value}
                type="button"
                size="sm"
                variant={item.value === preset ? "secondary" : "ghost"}
                aria-pressed={item.value === preset}
                className="justify-start"
                onClick={() => {
                  onPreset?.(item.value)
                  setOpen(false)
                }}
              >
                <ColorMark color={item.color} />
                {item.label}
              </Button>
            ))}
          </div>
        )}
        <div className={cn("flex flex-col gap-2", presets.length > 0 && "border-t pt-2")}>
          <span className="text-meta text-muted-foreground">Custom colour</span>
          <div role="group" aria-label="Custom colour" className="grid grid-cols-5 gap-1">
            {SWATCHES.map((swatch) => (
              <Button
                key={swatch.value}
                type="button"
                size="icon-sm"
                variant={!preset && swatch.value === value.toLowerCase() ? "secondary" : "ghost"}
                aria-label={swatch.label}
                aria-pressed={!preset && swatch.value === value.toLowerCase()}
                onClick={() => {
                  onColor(swatch.value)
                  setOpen(false)
                }}
              >
                <ColorMark className="size-4" color={swatch.value} />
              </Button>
            ))}
          </div>
          <div className="flex items-center gap-2">
            <Input
              aria-label="Hex colour"
              className="font-mono"
              maxLength={7}
              spellCheck={false}
              // A preset is chosen by name; its stored colour is not the theme's, so it is not shown.
              value={typed ?? (preset ? "" : value)}
              placeholder="#rrggbb"
              onChange={(event) => {
                setTyped(event.target.value)
                const hex = HEX.exec(event.target.value.trim())?.[1]
                if (hex) onColor(`#${hex.toLowerCase()}`)
              }}
              onKeyDown={(event) => {
                // The picker sits inside a form; Enter closes it and saves nothing.
                if (event.key !== "Enter") return
                event.preventDefault()
                setOpen(false)
              }}
            />
            <label
              className={cn(
                buttonVariants({ variant: "outline", size: "icon-sm" }),
                "relative shrink-0 focus-within:ring-[3px] focus-within:ring-ring/50",
              )}
            >
              <PipetteIcon />
              <input
                type="color"
                aria-label="Any colour"
                className="absolute inset-0 cursor-pointer opacity-0"
                value={HEX.test(value) ? value.toLowerCase() : "#000000"}
                onChange={(event) => {
                  setTyped(null)
                  onColor(event.target.value)
                }}
              />
            </label>
          </div>
        </div>
      </PopoverContent>
    </Popover>
  )
}
