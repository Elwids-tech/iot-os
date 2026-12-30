import * as React from "react"

import { Button } from "@iot-os/ui/components/button"
import { IconTile } from "@iot-os/ui/components/icon-tile"
import { Input } from "@iot-os/ui/components/input"
import { Popover, PopoverContent, PopoverTrigger } from "@iot-os/ui/components/popover"

export type IconChoice = {
  value: string
  label: string
  icon: React.ReactNode
  /** Other words the search finds it by, e.g. "freezer cold" for a snowflake. */
  words?: string
}

export type IconGroup = { label: string; icons: IconChoice[] }

const matches = (choice: IconChoice, typed: string) => `${choice.label} ${choice.value} ${choice.words ?? ""}`.toLowerCase().includes(typed)

/**
 * Chooses one icon from a set, in named groups with a search over them all. `none` offers
 * going back to the icon the record has without a choice. It only reports what was chosen.
 */
export function IconPicker({
  label,
  value,
  onChange,
  groups,
  none,
  color,
  disabled,
}: {
  /** What the icon is for, the button's name. */
  label: string
  /** The chosen icon; null for none of its own. */
  value: string | null
  onChange: (value: string | null) => void
  groups: IconGroup[]
  /** The icon shown without a choice, and what choosing none is called. */
  none: { label: string; icon: React.ReactNode }
  /** The colour the icons are drawn in. */
  color?: string | null
  disabled?: boolean
}) {
  const [open, setOpen] = React.useState(false)
  const [search, setSearch] = React.useState("")
  const typed = search.trim().toLowerCase()
  const chosen = groups.flatMap((group) => group.icons).find((choice) => choice.value === value)
  const found = groups
    .map((group) => ({ ...group, icons: typed ? group.icons.filter((choice) => matches(choice, typed)) : group.icons }))
    .filter((group) => group.icons.length > 0)
  const choose = (next: string | null) => {
    onChange(next)
    setOpen(false)
  }

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setSearch("")
        setOpen(next)
      }}
    >
      <PopoverTrigger asChild>
        <Button type="button" variant="outline" disabled={disabled} aria-label={`${label}: ${chosen?.label ?? none.label}`} className="max-w-full min-w-0 justify-start pl-1.5">
          <IconTile color={color}>{chosen?.icon ?? none.icon}</IconTile>
          <span className="truncate font-normal">{chosen?.label ?? none.label}</span>
        </Button>
      </PopoverTrigger>
      <PopoverContent align="start" aria-label={label} className="flex w-80 max-w-[calc(100vw-2rem)] flex-col gap-2 p-0">
        <div className="flex flex-col gap-2 p-3 pb-0">
          <Input
            aria-label="Search icons"
            placeholder="Search icons"
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            onKeyDown={(event) => {
              // The picker sits inside a form; Enter takes the first match and saves nothing.
              if (event.key !== "Enter") return
              event.preventDefault()
              const first = typed ? found[0]?.icons[0] : undefined
              if (first) choose(first.value)
            }}
          />
          {!typed && (
            <Button
              type="button"
              size="sm"
              variant={value === null ? "secondary" : "ghost"}
              aria-pressed={value === null}
              className="justify-start"
              onClick={() => choose(null)}
            >
              {none.icon}
              {none.label}
            </Button>
          )}
        </div>
        <div className="flex max-h-72 flex-col gap-3 overflow-y-auto border-t p-3" onWheel={(event) => event.stopPropagation()}>
          {found.length === 0 && <p className="text-body text-muted-foreground">No icon matches.</p>}
          {found.map((group) => (
            <div key={group.label} role="group" aria-label={group.label} className="flex flex-col gap-1">
              <span className="text-meta text-muted-foreground">{group.label}</span>
              <div className="grid grid-cols-8 gap-1 max-md:grid-cols-6">
                {group.icons.map((choice) => (
                  <Button
                    key={choice.value}
                    type="button"
                    size="icon-sm"
                    variant={choice.value === value ? "secondary" : "ghost"}
                    aria-label={choice.label}
                    aria-pressed={choice.value === value}
                    title={choice.label}
                    onClick={() => choose(choice.value)}
                  >
                    {choice.icon}
                  </Button>
                ))}
              </div>
            </div>
          ))}
        </div>
      </PopoverContent>
    </Popover>
  )
}
