import * as React from "react"
import { Link } from "react-router-dom"
import { ArrowDownUpIcon, ChevronRightIcon, SearchIcon, SearchXIcon, XIcon } from "lucide-react"

import { Button } from "@iot-os/ui/components/button"
import { Checkbox } from "@iot-os/ui/components/checkbox"
import { ActiveFilters, type DataFilter, type DataView } from "@iot-os/ui/components/data-table"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { FilterSearch } from "@iot-os/ui/components/filter-bar"
import { Panel } from "@iot-os/ui/components/panel"
import { RadioGroup, RadioGroupItem } from "@iot-os/ui/components/radio-group"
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
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { keepToastsAbove } from "@iot-os/ui/components/sonner"
import { ViewTabs } from "@iot-os/ui/components/view-tabs"
import { cn } from "@iot-os/ui/lib/utils"

/** What one row of a phone list says, top to bottom. */
export type PhoneRow = {
  /** The row's own name; two lines at most. */
  title: string
  /** A status mark before the title, with its words for screen readers. */
  lead?: React.ReactNode
  /** Follows the title, such as how often it repeated. */
  badge?: React.ReactNode
  /** The first line is in ink, the rest are quiet. */
  lines: React.ReactNode[]
  /** One thing to do with the row, at the right. Gone while selecting. */
  end?: React.ReactNode
  /** What the row reads now, at the right; a tap on it opens the row. Gone while selecting. */
  value?: React.ReactNode
  /** The title is a sentence that leads elsewhere: never cut, with an arrow after it. */
  leads?: boolean
  /** Why the last thing done to this row did not happen. */
  problem?: React.ReactNode
}

/** A run of rows under its own heading, which loads more of its own. */
export type PhoneSection<T> = {
  id: string
  /** Undefined for a list with one run that needs no heading. */
  title?: string
  /** Undefined while the first rows load. */
  rows: T[] | undefined
  error?: React.ReactNode
  hasMore?: boolean
  loadingMore?: boolean
  onMore?: () => void
}

/**
 * A list at phone width (spec 056): views, the active filters, and rows of three lines in
 * sections. The tools of its `DataTable` move to the page's header: `usePhoneSearch` and
 * `DataFilterSheet` as icons, sorting and **Select** behind **More actions**. Rows have
 * boxes only while `selecting`, and a tap then ticks the row instead of opening it.
 */
export function PhoneList<T>({
  label,
  noun,
  views,
  filters = [],
  filtered = false,
  onReset,
  lead,
  notice,
  sections,
  rowKey,
  row: describe,
  rowHref,
  onOpen,
  error,
  empty,
  selecting = false,
  selection,
  canSelect,
  action,
  children,
}: {
  /** Accessible name, e.g. "Alerts". */
  label: string
  /** Singular and plural: ["alert", "alerts"]. */
  noun: [string, string]
  views?: { label: string; value: string; options: DataView[]; onChange: (value: string) => void }
  filters?: DataFilter<T>[]
  filtered?: boolean
  onReset?: () => void
  /** Under the views, such as a link to what waits to be added. */
  lead?: React.ReactNode
  /** One line over the rows, such as readings that cannot be read now. */
  notice?: React.ReactNode
  sections: PhoneSection<T>[]
  rowKey: (row: T) => string
  row: (row: T) => PhoneRow
  /** Where a row leads; `onOpen` instead for a row that opens in place. */
  rowHref?: (row: T) => string
  onOpen?: (row: T) => void
  error?: React.ReactNode
  empty?: React.ReactNode
  selecting?: boolean
  selection?: { value: string[]; onChange: (keys: string[]) => void }
  canSelect?: (row: T) => boolean
  /** The button for the selected rows, in a bar at the bottom of the screen. */
  action?: React.ReactNode
  /** Under the rows, such as what the list leaves out. */
  children?: React.ReactNode
}) {
  const id = React.useId()
  const filled = sections.filter((section) => section.error || section.rows === undefined || section.rows.length > 0)
  const chosen = new Set(selection?.value)
  return (
    <div data-slot="phone-list" className="flex min-w-0 flex-1 flex-col gap-3">
      {views && (
        <ViewTabs
          label={views.label}
          value={views.value}
          options={views.options}
          onChange={views.onChange}
          className="w-full *:flex-auto"
        />
      )}
      <ActiveFilters filters={filters} onReset={onReset} />
      {lead}
      {notice && <p role="status" className="text-body text-muted-foreground">{notice}</p>}
      {error ? (
        <Panel className="p-4">{error}</Panel>
      ) : filled.length === 0 ? (
        <Panel>
          {filtered ? (
            <EmptyState
              inset
              icon={<SearchXIcon />}
              title={`No matching ${noun[1]}`}
              description="Try another search, or clear the filters."
              action={
                onReset && (
                  <Button variant="outline" size="sm" onClick={onReset}>
                    Clear filters
                  </Button>
                )
              }
            />
          ) : (
            (empty ?? <EmptyState inset title={`No ${noun[1]} yet`} />)
          )}
        </Panel>
      ) : (
        filled.map((section, index) => (
          <section
            key={section.id}
            aria-labelledby={section.title ? `${id}-${section.id}` : undefined}
            className={cn("flex min-w-0 flex-col gap-2", index > 0 && "mt-1")}
          >
            {section.title && (
              <h2 id={`${id}-${section.id}`} className="text-heading">
                {section.title}
              </h2>
            )}
            <Panel>
              {section.error ? (
                <div className="p-4">{section.error}</div>
              ) : (
                <ul
                  aria-label={section.title ? `${label}, ${section.title}` : label}
                  aria-busy={section.rows === undefined || undefined}
                  className="divide-y"
                >
                  {section.rows === undefined
                    ? Array.from({ length: 3 }, (_, line) => (
                        <li key={line} className="flex flex-col gap-2 px-3.5 py-3">
                          <Skeleton className="h-4 w-2/3" />
                          <Skeleton className="h-3 w-1/2" />
                          <Skeleton className="h-3 w-1/3" />
                        </li>
                      ))
                    : section.rows.map((item) => {
                        const key = rowKey(item)
                        const may = canSelect?.(item) ?? true
                        return (
                          <Row
                            key={key}
                            row={describe(item)}
                            href={rowHref?.(item)}
                            onOpen={onOpen && (() => onOpen(item))}
                            box={
                              selecting && selection
                                ? {
                                    checked: chosen.has(key),
                                    disabled: !may,
                                    onChange: (checked) =>
                                      selection.onChange(
                                        checked ? [...selection.value, key] : selection.value.filter((other) => other !== key),
                                      ),
                                  }
                                : undefined
                            }
                          />
                        )
                      })}
                </ul>
              )}
              {section.hasMore && !section.error && (
                <div className="border-t p-1">
                  <Button variant="ghost" className="w-full" disabled={section.loadingMore} onClick={section.onMore}>
                    {section.loadingMore ? "Loading…" : "Show more"}
                  </Button>
                </div>
              )}
            </Panel>
          </section>
        ))
      )}
      {children}
      {action && (
        <div
          ref={keepToastsAbove}
          data-sticky-bar=""
          className="sticky bottom-0 z-20 -mx-4 mt-auto border-t bg-background px-4 py-3 [&>[data-slot=button]]:w-full"
        >
          {action}
        </div>
      )}
    </div>
  )
}

const rowLink =
  "min-w-0 text-left text-base leading-snug font-medium text-foreground outline-none after:absolute after:inset-0"

function Row({
  row,
  href,
  onOpen,
  box,
}: {
  row: PhoneRow
  href?: string
  onOpen?: () => void
  box?: { checked: boolean; disabled: boolean; onChange: (checked: boolean) => void }
}) {
  const link = cn(rowLink, !row.leads && "line-clamp-2")
  const text = (
    <span className={cn("flex min-w-0 flex-col", row.leads ? "flex-1" : "grow basis-40")}>
      <span className="flex min-w-0 flex-wrap items-baseline gap-x-2">
        {box ? (
          <span className="line-clamp-2 min-w-0 text-base leading-snug font-medium">{row.title}</span>
        ) : href ? (
          <Link to={href} data-row-link="" className={link}>
            {row.title}
          </Link>
        ) : (
          <button type="button" data-row-link="" onClick={onOpen} className={link}>
            {row.title}
          </button>
        )}
        {row.badge}
      </span>
      {row.lines.map(
        (line, index) =>
          line && (
            <span key={index} className={cn("block min-w-0 text-body", index > 0 && "text-muted-foreground")}>
              {line}
            </span>
          ),
      )}
      {row.problem && (
        <span role="alert" className="mt-1 block text-body text-destructive">
          {row.problem}
        </span>
      )}
    </span>
  )
  // The mark and the box sit beside the title's first line.
  const lead = (node: React.ReactNode) => <span className="flex h-5.5 shrink-0 items-center">{node}</span>
  return (
    <li
      data-slot="phone-row"
      data-state={box?.checked ? "selected" : undefined}
      // With large text what follows the text takes a line of its own rather than squeezing it.
      className="relative flex min-h-11.5 min-w-0 flex-wrap items-center gap-x-2 pr-2 pl-3.5 data-[state=selected]:bg-accent has-[[data-row-link]:focus-visible]:ring-2 has-[[data-row-link]:focus-visible]:ring-ring has-[[data-row-link]:focus-visible]:ring-inset"
    >
      {box ? (
        <label className="flex min-w-0 flex-1 items-start gap-3 py-2.5">
          {lead(
            <Checkbox
              aria-label={`Select ${row.title}`}
              checked={box.checked}
              disabled={box.disabled}
              onCheckedChange={(checked) => box.onChange(checked === true)}
            />,
          )}
          {text}
        </label>
      ) : (
        <div className="flex min-w-0 grow basis-52 items-start gap-3 py-2.5">
          {row.lead && lead(row.lead)}
          {text}
          {row.leads && lead(<ChevronRightIcon aria-hidden="true" className="mr-1.5 size-4 text-muted-foreground" />)}
        </div>
      )}
      {row.value && !box && <div className="ml-auto flex shrink-0 justify-end py-1.5 pr-1.5 text-right">{row.value}</div>}
      {/* Above the link that fills the row, so a tap on it does not open the row. */}
      {row.end && !box && <div className="relative z-10 ml-auto flex shrink-0 items-center py-1">{row.end}</div>}
    </li>
  )
}

/**
 * A phone list's search: an icon for the page's header that opens a field under it, and
 * **Cancel**, which clears and closes it. It stays open while it holds a search.
 */
export function usePhoneSearch({ label, placeholder, value, onChange }: { label: string; placeholder?: string; value: string; onChange: (value: string) => void }) {
  const [opened, setOpened] = React.useState(false)
  const button = React.useRef<HTMLButtonElement>(null)
  const open = opened || Boolean(value)
  return {
    button: (
      <Button
        ref={button}
        variant="ghost"
        size="icon-sm"
        aria-label={label}
        aria-expanded={open}
        onClick={() => setOpened(true)}
      >
        <SearchIcon />
      </Button>
    ),
    field: open && (
      <div role="search" className="flex w-full items-center gap-2 pb-1">
        <FilterSearch
          label={label}
          placeholder={placeholder}
          value={value}
          autoFocus={opened}
          onChange={(event) => onChange(event.target.value)}
          className="min-w-0 flex-1"
        />
        <Button
          variant="ghost"
          size="sm"
          onClick={() => {
            onChange("")
            setOpened(false)
            button.current?.focus()
          }}
        >
          Cancel
        </Button>
      </div>
    ),
  }
}

/**
 * How a phone list is ordered: an entry of **More actions** that says the order and opens the
 * choices in a sheet. The list changes as one is picked.
 */
export function PhoneSort({
  label,
  value,
  options,
  onChange,
}: {
  /** What is sorted, e.g. "devices". */
  label: string
  value: string
  options: { value: string; label: string }[]
  onChange: (value: string) => void
}) {
  const id = React.useId()
  return (
    <Sheet>
      <SheetTrigger asChild>
        <Button variant="ghost" size="sm" className="h-auto py-2 text-left whitespace-normal">
          <ArrowDownUpIcon data-icon="inline-start" />
          <span className="min-w-0">Sort: {options.find((option) => option.value === value)?.label ?? "as listed"}</span>
        </Button>
      </SheetTrigger>
      <SheetContent side="bottom" className="max-h-[85dvh] gap-0 rounded-t-panel">
        <SheetHeader className="border-b pr-14">
          <SheetTitle className="text-heading">Sort {label}</SheetTitle>
          <SheetDescription className="sr-only">The list changes as you pick one.</SheetDescription>
        </SheetHeader>
        <RadioGroup aria-label={`Sort ${label}`} value={value} onValueChange={onChange} className="min-h-0 flex-1 gap-0 overflow-y-auto px-4 py-2">
          {options.map((option) => (
            <label key={option.value} htmlFor={`${id}-${option.value}`} className="flex min-h-11 items-center gap-3 py-1">
              <RadioGroupItem id={`${id}-${option.value}`} value={option.value} />
              {option.label}
            </label>
          ))}
        </RadioGroup>
        <SheetFooter className="border-t">
          <SheetClose asChild>
            <Button>Done</Button>
          </SheetClose>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}

/** The header while rows are being selected: stop, how many, and every row at once. */
export function PhoneSelectBar({ count, onStop, children }: { count: number; onStop: () => void; children?: React.ReactNode }) {
  return (
    <header data-slot="page-header" data-phone-bar="inner">
      <div className="flex min-h-14 flex-wrap items-center gap-2 py-1.5 pr-3 pl-2">
        <Button variant="ghost" size="icon-sm" aria-label="Stop selecting" onClick={onStop} autoFocus>
          <XIcon />
        </Button>
        <h1 aria-live="polite" className="min-w-0 flex-1 basis-24 text-base leading-snug font-semibold">
          {count ? `${count.toLocaleString()} selected` : "Select"}
        </h1>
        {children}
      </div>
    </header>
  )
}
