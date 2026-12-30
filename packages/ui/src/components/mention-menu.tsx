"use client"

import { useEffect, useRef, type ReactNode } from "react"
import { cn } from "@iot-os/ui/lib/utils"
import { Popover, PopoverAnchor, PopoverContent } from "@iot-os/ui/components/popover"

export type MentionOption = {
  id: string
  name: string
  /** What tells it from another of the same name, such as its place. */
  detail?: string
  icon?: ReactNode
}
export type MentionGroup = { label: string; options: MentionOption[] }

/** The id of an option's element, for the text box's `aria-activedescendant`. */
export const mentionOptionId = (menu: string, option: string) => `${menu}-${option.replace(/[^\w-]/g, "_")}`

/**
 * What can be named with "@", over the text box it is typed in. The box keeps the focus and
 * the keys, and says which option is active with `aria-activedescendant`. `children` is what
 * the menu stands on, whose width it takes.
 */
export function MentionMenu({
  id,
  open,
  label,
  groups,
  active,
  onActive,
  onPick,
  onClose,
  status,
  side = "top",
  children,
}: {
  id: string
  open: boolean
  label: string
  groups: MentionGroup[]
  /** The option the keys are on. */
  active: string | null
  onActive: (option: string) => void
  onPick: (option: string) => void
  onClose: () => void
  /** Said instead of options, or under them: that it is looking, or found nothing. */
  status?: ReactNode
  side?: "top" | "bottom"
  children: ReactNode
}) {
  const anchor = useRef<HTMLDivElement>(null)
  const listed = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (open && active) listed.current?.querySelector(`#${CSS.escape(mentionOptionId(id, active))}`)?.scrollIntoView({ block: "nearest" })
  }, [open, active, id])
  return (
    <Popover open={open} onOpenChange={(next) => !next && onClose()}>
      <PopoverAnchor asChild>
        <div ref={anchor}>{children}</div>
      </PopoverAnchor>
      <PopoverContent
        side={side}
        align="start"
        className="w-(--radix-popover-trigger-width) max-w-lg gap-0 p-1"
        role="presentation"
        onOpenAutoFocus={(event) => event.preventDefault()}
        onCloseAutoFocus={(event) => event.preventDefault()}
        // Typing and clicking in the box go on: it is part of the menu.
        onInteractOutside={(event) => anchor.current?.contains(event.target as Node) && event.preventDefault()}
        onEscapeKeyDown={(event) => event.preventDefault()}
      >
        <div
          ref={listed}
          id={id}
          role="listbox"
          aria-label={label}
          // It scrolls, so the keyboard can reach it; a click leaves the focus and caret in the box.
          tabIndex={0}
          onMouseDown={(event) => event.preventDefault()}
          className="max-h-72 overflow-y-auto outline-none"
        >
          {groups.map((group) => (
            <div key={group.label} role="group" aria-label={group.label} className="py-0.5">
              <div aria-hidden className="px-2 py-1 text-meta font-medium text-muted-foreground">
                {group.label}
              </div>
              {group.options.map((option) => (
                <div
                  key={option.id}
                  id={mentionOptionId(id, option.id)}
                  role="option"
                  aria-selected={option.id === active}
                  className={cn(
                    "flex min-h-8 cursor-default items-center gap-2 rounded-md px-2 py-1 text-body select-none pointer-coarse:min-h-11 [&_svg]:size-4 [&_svg]:shrink-0 [&_svg]:text-muted-foreground",
                    option.id === active && "bg-accent text-accent-foreground",
                  )}
                  onPointerMove={() => option.id !== active && onActive(option.id)}
                  onClick={() => onPick(option.id)}
                >
                  {option.icon}
                  <span className="min-w-0 truncate" title={option.name}>{option.name}</span>
                  {option.detail && <span title={option.detail} className="ml-auto max-w-[45%] shrink-0 truncate pl-2 text-meta text-muted-foreground">{option.detail}</span>}
                </div>
              ))}
            </div>
          ))}
        </div>
        <div role="status" className={cn("text-meta text-muted-foreground", status && "px-2 py-1.5")}>
          {status}
        </div>
      </PopoverContent>
    </Popover>
  )
}
