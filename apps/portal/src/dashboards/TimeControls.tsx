import { useState, type ReactNode } from "react"
import type { DashboardView } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@iot-os/ui/components/popover"
import { Field, FieldError, FieldGroup, FieldLabel } from "@iot-os/ui/components/field"
import { Input } from "@iot-os/ui/components/input"
import {
  SegmentedControl,
  SegmentedControlItem,
} from "@iot-os/ui/components/segmented-control"
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from "@iot-os/ui/components/sheet"
import { Toggle } from "@iot-os/ui/components/toggle"
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile"
import { cn } from "@iot-os/ui/lib/utils"
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@iot-os/ui/components/select"
import {
  ChevronDownIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  ClockIcon,
  RefreshCwIcon,
  ZoomOutIcon,
} from "lucide-react"
import {
  absoluteError,
  dateInput,
  inputDate,
  MAX_ABSOLUTE_DAYS,
  PRESETS,
  PRESET_LABELS,
  resolveRange,
  timeLabel,
} from "./model"

/**
 * Dashboard time controls: quick ranges apply on click; only a custom range needs Apply.
 * `compact` (the dashboard's title row) and phones (under 768 px) show one **Time range**
 * button that opens every control, in a popover or on a phone in a sheet from the bottom:
 * quick ranges, the custom range, stepping, compare, time zone and refresh. Without `compact`, wider screens get them as a bar.
 * `compact="full"` always writes the whole range on the button, for a chart of its own.
 */
export function TimeControls({
  view,
  defaults,
  compare,
  compact = false,
  label = "Dashboard time controls",
  rangeText,
  children,
  onChange,
  onCompare,
  onRefresh,
}: {
  view: DashboardView
  /** Saved dashboard defaults; "Back to latest" returns to their relative range. */
  defaults: DashboardView
  compare: boolean
  /** One button for a title row, instead of a bar of its own. */
  compact?: boolean | "full"
  label?: string
  /** A shorter way to write the range on the button. */
  rangeText?: string
  /** Beside the controls, e.g. the "Updated" time. */
  children?: ReactNode
  onChange: (view: DashboardView) => void
  /** Left out where the period before can't be drawn. */
  onCompare?: (compare: boolean) => void
  onRefresh: () => void
}) {
  const [open, setOpen] = useState(false)
  const window = resolveRange(view.range)
  const [from, setFrom] = useState("")
  const [to, setTo] = useState("")
  const [error, setError] = useState<string | null>(null)
  const absolute = view.range.mode === "absolute"
  function begin(next: boolean) {
    if (next) {
      setFrom(dateInput(window.from, view.timezone))
      setTo(dateInput(window.to, view.timezone))
      setError(null)
    }
    setOpen(next)
  }
  function move(direction: -1 | 1 | 0) {
    const start = Date.parse(window.from),
      end = Date.parse(window.to),
      duration = end - start
    const nextEnd = Math.min(
      Date.now(),
      direction === 0 ? end : end + direction * duration,
    )
    const nextDuration =
      direction === 0 ? Math.min(duration * 2, PRESETS["30d"] * 3) : duration
    onChange({
      ...view,
      range: {
        mode: "absolute",
        from: new Date(nextEnd - nextDuration).toISOString(),
        to: new Date(nextEnd).toISOString(),
      },
    })
  }
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone
  const phone = useIsMobile()
  const rangeLabel = rangeText ?? (absolute
    ? `${timeLabel(window.from, view.timezone)} to ${timeLabel(window.to, view.timezone)}`
    : PRESET_LABELS[view.range.mode === "relative" ? view.range.preset : "6h"])
  const quickRanges = (
    <SegmentedControl
      wrap={Boolean(compact)}
      aria-label="Quick ranges"
      className={cn(phone && "grid w-full grid-cols-[repeat(auto-fill,minmax(max(4rem,30%),1fr))] gap-1")}
      value={view.range.mode === "relative" ? view.range.preset : ""}
      onValueChange={(preset) =>
        preset &&
        onChange({
          ...view,
          range: { mode: "relative", preset: preset as keyof typeof PRESETS },
        })
      }
    >
      {Object.entries(PRESET_LABELS).map(([key, text]) => (
        <SegmentedControlItem key={key} value={key} aria-label={text} title={text}>
          {key}
        </SegmentedControlItem>
      ))}
    </SegmentedControl>
  )
  const customRange = (
    <form
      className="flex flex-col gap-4"
      onSubmit={(event) => {
        event.preventDefault()
        const start = inputDate(from, view.timezone),
          end = inputDate(to, view.timezone)
        const issue = absoluteError(start, end)
        if (issue) {
          setError(issue)
          return
        }
        onChange({ ...view, range: { mode: "absolute", from: start, to: end } })
        setOpen(false)
      }}
    >
      <h2 className="text-sm font-medium">Custom range</h2>
      <FieldGroup className="grid gap-4 sm:grid-cols-2">
        <Field data-invalid={Boolean(error)}>
          <FieldLabel htmlFor="range-from">From</FieldLabel>
          <Input
            id="range-from"
            type="datetime-local"
            step="1"
            value={from}
            aria-invalid={Boolean(error)}
            onChange={(e) => {
              setFrom(e.target.value)
              setError(null)
            }}
          />
        </Field>
        <Field data-invalid={Boolean(error)}>
          <FieldLabel htmlFor="range-to">To</FieldLabel>
          <Input
            id="range-to"
            type="datetime-local"
            step="1"
            value={to}
            aria-invalid={Boolean(error)}
            onChange={(e) => {
              setTo(e.target.value)
              setError(null)
            }}
          />
        </Field>
      </FieldGroup>
      <p className="text-xs text-muted-foreground">
        {view.timezone === "utc" ? "UTC" : `Browser time (${zone})`}. Up
        to {MAX_ABSOLUTE_DAYS} days; device retention may be shorter.
      </p>
      {error && <FieldError>{error}</FieldError>}
      <div className="flex justify-end gap-2">
        {!phone && (
          <Button type="button" variant="outline" onClick={() => setOpen(false)}>
            Cancel
          </Button>
        )}
        <Button type="submit" variant={phone ? "outline" : "default"}>Apply time range</Button>
      </div>
    </form>
  )
  const backToLatest = absolute && (
          <Button
            variant="ghost"
            size="sm"
            onClick={() =>
              onChange({
                ...view,
                range:
                  defaults.range.mode === "relative"
                    ? defaults.range
                    : { mode: "relative", preset: "6h" },
              })
            }
          >
            Back to latest
          </Button>
        )
    const stepping = (
      <>
        <div className="flex">
          <Button
            variant="outline"
            size="icon-sm"
            aria-label="Previous interval"
            onClick={() => move(-1)}
          >
            <ChevronLeftIcon />
          </Button>
          <Button
            variant="outline"
            size="icon-sm"
            aria-label="Next interval"
            disabled={Date.parse(window.to) >= Date.now() - 1000}
            onClick={() => move(1)}
          >
            <ChevronRightIcon />
          </Button>
        </div>
        <Button
          variant="outline"
          size="icon-sm"
          aria-label="Zoom out"
          onClick={() => move(0)}
        >
          <ZoomOutIcon />
        </Button>
      </>
  )
  const compareToggle = onCompare && (
    <Toggle
      variant="outline"
      size="sm"
      pressed={compare}
      onPressedChange={onCompare}
      aria-label="Compare previous period"
      title="Compare previous period"
    >
      Compare
    </Toggle>
  )
  const timezoneGroup = (
    <SegmentedControl
      aria-label="Timezone"
      value={view.timezone}
      onValueChange={(timezone) =>
        timezone &&
        onChange({ ...view, timezone: timezone as DashboardView["timezone"] })
      }
    >
      <SegmentedControlItem value="browser" title={zone}>
        Browser
      </SegmentedControlItem>
      <SegmentedControlItem value="utc">UTC</SegmentedControlItem>
    </SegmentedControl>
  )
  const refreshing = (
    <>
      <div className="flex items-center gap-1.5">
        <Select
          value={String(view.refresh)}
          disabled={absolute}
          onValueChange={(value) =>
            onChange({ ...view, refresh: Number(value) as DashboardView["refresh"] })
          }
        >
          <SelectTrigger
            size="sm"
            aria-label="Auto refresh"
            aria-describedby={absolute ? "refresh-reason" : undefined}
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              {[0, 5, 10, 30, 60].map((n) => (
                <SelectItem key={n} value={String(n)}>
                  {n ? `Auto ${n} s` : "Auto off"}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
        {absolute && (
          <span id="refresh-reason" className="text-xs text-muted-foreground">
            Fixed range
          </span>
        )}
      </div>
      <Button
        variant="outline"
        size="icon-sm"
        aria-label={compact === "full" ? "Refresh" : "Refresh dashboard"}
        onClick={onRefresh}
      >
        <RefreshCwIcon />
      </Button>
    </>
  )
  const trigger = (
    <Button
      variant={absolute ? "secondary" : "outline"}
      size={phone || compact === "full" ? "sm" : "default"}
      className={cn("min-w-0", phone || compact === "full" ? "max-w-full" : "max-w-40 xl:max-w-72")}
      title={phone ? undefined : rangeLabel}
    >
      {!phone && <ClockIcon data-icon="inline-start" />}
      <span className="truncate">
        <span className="sr-only">Time range: </span>
        {/* Under 1280 px a title row has room for the short form only ("6h"). */}
        {phone || compact === "full" || absolute || view.range.mode !== "relative" ? (
          rangeLabel
        ) : (
          <>
            <span className="xl:hidden">{view.range.preset}</span>
            <span className="max-xl:hidden">{rangeLabel}</span>
          </>
        )}
      </span>
      <ChevronDownIcon data-icon="inline-end" />
    </Button>
  )
  const everything = (
    <>
      {quickRanges}
      {backToLatest}
      <div className="flex flex-wrap items-center gap-2">
        {stepping}
        {compareToggle}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {timezoneGroup}
        {refreshing}
      </div>
      <div className="border-t pt-4">{customRange}</div>
    </>
  )
  if (phone)
    return (
      <div role="group" aria-label={label} className="flex w-full flex-wrap items-center gap-2 gap-y-1 py-0.5">
        <Sheet open={open} onOpenChange={begin}>
          <SheetTrigger asChild>{trigger}</SheetTrigger>
          <SheetContent side="bottom" className="max-h-[85dvh] gap-0 rounded-t-panel">
            <SheetHeader className="border-b pr-14">
              <SheetTitle className="text-heading">Time range</SheetTitle>
              <SheetDescription className="sr-only">The page changes as you choose. Only a custom range waits for Apply.</SheetDescription>
            </SheetHeader>
            <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto p-4">{everything}</div>
            <SheetFooter className="border-t">
              <SheetClose asChild>
                <Button>Done</Button>
              </SheetClose>
            </SheetFooter>
          </SheetContent>
        </Sheet>
        <span className="ml-auto">{children}</span>
      </div>
    )
  if (compact)
    return (
      <div role="group" aria-label={label} className="flex min-w-0 items-center gap-2">
        {children && <span className="shrink-0 max-xl:hidden">{children}</span>}
        <Popover open={open} onOpenChange={begin}>
          <PopoverTrigger asChild>{trigger}</PopoverTrigger>
          <PopoverContent
            align="end"
            collisionPadding={8}
            aria-label="Time range"
            className="max-h-[80dvh] w-[min(30rem,calc(100vw-2rem))] gap-4 overflow-y-auto"
          >
            {everything}
          </PopoverContent>
        </Popover>
      </div>
    )
  return (
    <div
      role="group"
      aria-label={label}
      className="flex w-full flex-wrap items-center gap-x-2 gap-y-1 py-0.5"
    >
      {quickRanges}
      <Popover open={open} onOpenChange={begin}>
        <PopoverTrigger asChild>
          <Button
            variant={absolute ? "secondary" : "outline"}
            size="sm"
            className="max-w-full min-w-0"
            title={absolute ? rangeLabel : undefined}
          >
            <span className="truncate">{absolute ? rangeLabel : "Custom"}</span>
            <ChevronDownIcon data-icon="inline-end" />
          </Button>
        </PopoverTrigger>
        <PopoverContent
          align="start"
          className="w-[min(30rem,calc(100vw-2rem))]"
        >
          {customRange}
        </PopoverContent>
      </Popover>
      {backToLatest}
      {stepping}
      {compareToggle}
      {timezoneGroup}
      {refreshing}
      <span className="ml-auto">{children}</span>
    </div>
  )
}
