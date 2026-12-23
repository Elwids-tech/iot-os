import * as React from "react"
import { SearchIcon } from "lucide-react"

import { cn } from "@iot-os/ui/lib/utils"

/**
 * What an app puts in the Forge top bar (ADR-066). `PageHeader` shows it from 768 px in
 * the Forge skin only; the older skins and phones keep these in the sidebar.
 */
export const ShellBarContext = React.createContext<{
  /** A `ShellSearch`. */
  search?: React.ReactNode
  /** What the person watches everywhere, such as active alerts and a clock. */
  status?: React.ReactNode
  /** The account menu, at the right end of the bar. */
  account?: React.ReactNode
} | null>(null)

/**
 * Opens the command palette. It looks like a field and gives way first: in a tight bar it
 * shrinks to its icon, so the page's title and actions keep their room.
 */
export function ShellSearch({
  label,
  shortcut = "⌘K",
  className,
  ...props
}: Omit<React.ComponentProps<"button">, "children"> & { label: string; shortcut?: string }) {
  return (
    <button
      type="button"
      data-slot="shell-search"
      aria-label={label}
      title={label}
      className={cn(
        "@container/search flex h-8 w-0 max-w-55 min-w-8 flex-1 items-center gap-2 overflow-hidden rounded-lg border border-input bg-input-fill px-[calc(--spacing(2)-1px)] text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50",
        className,
      )}
      {...props}
    >
      <SearchIcon className="size-4 shrink-0" aria-hidden />
      <span className="min-w-0 truncate @max-[6rem]/search:hidden">{label}</span>
      <kbd className="ml-auto shrink-0 rounded-sm border px-1 font-mono text-micro @max-[9rem]/search:hidden">{shortcut}</kbd>
    </button>
  )
}

const clock = () =>
  new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23" })

/** The time on this device, to the second, so a wall display shows it is alive. Hidden in a tight bar. */
export function ShellClock({ className }: { className?: string }) {
  const [now, setNow] = React.useState(clock)
  React.useEffect(() => {
    const timer = setInterval(() => setNow(clock()), 1000)
    return () => clearInterval(timer)
  }, [])
  return (
    <span
      data-slot="shell-clock"
      title="The time on this device"
      className={cn("font-mono text-xs text-foreground @max-5xl/bar:hidden", className)}
    >
      {now}
    </span>
  )
}

/** The round button that opens the account menu. */
export function ShellAccountButton({ initials, name, className, ...props }: Omit<React.ComponentProps<"button">, "children"> & { initials: string; name: string }) {
  return (
    <button
      type="button"
      data-slot="shell-account"
      aria-label={`Account: ${name}`}
      title={name}
      className={cn(
        "grid size-8 shrink-0 place-items-center rounded-full border bg-card text-micro font-semibold text-foreground outline-none hover:border-input focus-visible:ring-3 focus-visible:ring-ring/50 aria-expanded:border-input",
        className,
      )}
      {...props}
    >
      <span aria-hidden="true">{initials}</span>
    </button>
  )
}
