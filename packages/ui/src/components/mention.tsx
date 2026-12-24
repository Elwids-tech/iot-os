"use client"

import { useLayoutEffect, useRef, type ComponentProps, type ReactNode } from "react"
import { Slot } from "radix-ui"
import { InputGroupTextarea } from "@iot-os/ui/components/input-group"
import { cn } from "@iot-os/ui/lib/utils"

/**
 * Something of the organization that is named in a text: an outline and a text of one
 * colour, on no background of its own. `asChild` makes it a link.
 */
export function Mention({ asChild = false, className, ...props }: ComponentProps<"span"> & { asChild?: boolean }) {
  const Comp = asChild ? Slot.Root : "span"
  return (
    <Comp
      data-slot="mention"
      className={cn(
        "rounded-sm border border-current box-decoration-clone px-1 py-px text-mention outline-none focus-visible:ring-2 focus-visible:ring-ring [a]:hover:underline [&_svg]:mr-1 [&_svg]:inline [&_svg]:size-3.5 [&_svg]:align-[-0.15em]",
        className,
      )}
      {...props}
    />
  )
}

export type MentionRange = { start: number; end: number }

const box = "px-3 pt-3 pb-2 text-base md:text-sm"

/**
 * A text box, in an `InputGroup`, with a tag around each name in `mentions`. What is seen is
 * a copy of the text behind the box, whose own text is clear, so typing, selecting and
 * undoing stay the browser's own.
 */
export function MentionTextarea({ value, mentions, className, onScroll, ...props }: Omit<ComponentProps<"textarea">, "value"> & { value: string; mentions: MentionRange[] }) {
  const behind = useRef<HTMLDivElement>(null)
  const area = useRef<HTMLDivElement>(null)
  // With a scrollbar the lines are shorter, in the copy as well.
  const follow = () => {
    const field = area.current?.querySelector("textarea")
    if (!field || !behind.current) return
    behind.current.style.width = `${field.clientWidth}px`
    behind.current.scrollTop = field.scrollTop
  }
  useLayoutEffect(follow)
  const parts: ReactNode[] = []
  let from = 0
  for (const { start, end } of mentions) {
    parts.push(
      value.slice(from, start),
      <mark key={start} data-slot="mention" className="rounded-xs bg-transparent box-decoration-clone text-mention outline outline-offset-0 outline-current">
        {value.slice(start, end)}
      </mark>,
    )
    from = end
  }
  return (
    <div ref={area} className="relative flex w-full flex-1">
      <div
        ref={behind}
        aria-hidden
        className={cn("pointer-events-none absolute inset-y-0 left-0 overflow-hidden wrap-break-word whitespace-pre-wrap text-foreground select-none forced-colors:hidden", box, className)}
      >
        {parts}
        {value.slice(from)}
        {/* A last empty line has its height too. */}
        {"\u200b"}
      </div>
      <InputGroupTextarea
        value={value}
        className={cn("relative text-transparent caret-foreground selection:bg-primary/40 selection:text-transparent", box, className)}
        onScroll={(event) => {
          follow()
          onScroll?.(event)
        }}
        {...props}
      />
    </div>
  )
}
