import * as React from "react"
import { Link, useNavigate, type LinkProps } from "react-router-dom"
import {
  columnVisibilityFeature,
  createColumnHelper,
  createPaginatedRowModel,
  createSortedRowModel,
  functionalUpdate,
  rowPaginationFeature,
  rowSelectionFeature,
  rowSortingFeature,
  sortFn_alphanumeric,
  tableFeatures,
  useTable,
  type ColumnVisibilityState,
  type PaginationState,
  type RowData,
  type RowSelectionState,
  type SortingState,
  type Updater,
} from "@tanstack/react-table"
import {
  ArrowDownIcon,
  ArrowUpDownIcon,
  ArrowUpIcon,
  ChevronDownIcon,
  Columns3Icon,
  DownloadIcon,
  EllipsisIcon,
  ListFilterIcon,
  SearchXIcon,
  XIcon,
} from "lucide-react"

import { Button } from "@iot-os/ui/components/button"
import { Checkbox } from "@iot-os/ui/components/checkbox"
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@iot-os/ui/components/dropdown-menu"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { FilterSearch } from "@iot-os/ui/components/filter-bar"
import { Pager } from "@iot-os/ui/components/pager"
import { Panel, PanelFooter } from "@iot-os/ui/components/panel"
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@iot-os/ui/components/popover"
import {
  SearchableMultiSelect,
  SearchableSelect,
} from "@iot-os/ui/components/searchable-select"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@iot-os/ui/components/select"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { keepToastsAbove } from "@iot-os/ui/components/sonner"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@iot-os/ui/components/table"
import { Tooltip, TooltipContent, TooltipTrigger } from "@iot-os/ui/components/tooltip"
import { ViewTabs, type ViewTab } from "@iot-os/ui/components/view-tabs"
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile"
import { FilterSheet } from "@iot-os/ui/components/filter-sheet"
import { csvCell } from "@iot-os/ui/lib/csv"
import { formatNumber } from "@iot-os/ui/lib/format"
import { cn } from "@iot-os/ui/lib/utils"

/** One column, described by the page. DataTable owns the markup, sorting, visibility and phone layout. */
export type DataColumn<T> = {
  id: string
  header: string
  /** Keeps the header for screen readers only, e.g. a star toggle column. */
  headerHidden?: boolean
  cell: (row: T) => React.ReactNode
  /** Plain value for sorting, client search, summaries and CSV export. */
  value?: (row: T) => string | number | null | undefined
  sortable?: boolean
  /** Client tables search this column's value. */
  searchable?: boolean
  /** False keeps the column out of the Columns menu. Every column but the first can be hidden by default. */
  hideable?: boolean
  /** Hidden until the viewer turns it on under Columns. */
  hidden?: boolean
  align?: "start" | "end"
  className?: string
  /** Summary row over the page and over each group. */
  summary?: "sum" | "average" | "count" | ((rows: T[]) => React.ReactNode)
  /** Phone layout: one title, one badge, the rest as "Header value" lines unless hidden. */
  mobile?: "title" | "badge" | "meta" | "hidden"
}

export type DataFilter<T> = {
  id: string
  /** Names the filter on its chip and, unless `fieldLabel` says more, over its picker. */
  label: string
  /** The picker's own label inside Filters, e.g. "Other statuses" beside status tabs. */
  fieldLabel?: string
  options: { value: string; label: string }[]
  value: string[]
  onChange: (value: string[]) => void
  multiple?: boolean
  /** Names the choice for no value, e.g. "Not archived" when the default leaves rows out; "Any <label>" otherwise. */
  anyLabel?: string
  /** Client tables keep rows that match; server tables filter in the request instead. */
  match?: (row: T, value: string[]) => boolean
  /** The page's own picker, for choices too many to list, such as places; `options` then only names the chosen value. */
  control?: React.ReactNode
}

export type DataView = ViewTab

export type DataGroup<T> = {
  id: string
  label: string
  value: (row: T) => string | null | undefined
  /** Follows the row count in the group's heading, e.g. "2 offline"; null for nothing to say. */
  note?: (rows: T[]) => React.ReactNode
}

export type BulkContext<T> = {
  /** Selected rows that are loaded; on server tables, rows from other pages are not. */
  rows: T[]
  ids: string[]
  clear: () => void
}

export type DataTableProps<T> = {
  /** Remembers column and grouping choices per viewer. */
  id: string
  /** Accessible name, e.g. "Devices". */
  label: string
  /** Singular and plural for counts: ["device", "devices"]. */
  noun: [string, string]
  /** Undefined while the first page loads. */
  rows: T[] | undefined
  rowKey: (row: T) => string
  /** Names the row for assistive tech: "Select Boiler room sensor", "Actions for Boiler room sensor". */
  rowLabel?: (row: T) => string
  columns: DataColumn<T>[]
  /**
   * Draws each row as a card of this content, side by side, in place of the table: a list of
   * things that are known by how they look. Put the `RowLink` in it; the row's menu is added.
   * Not with `selectable` or `groups`. The page offers the choice, with a `ToolbarButton`.
   */
  gallery?: (row: T) => React.ReactNode
  /** The whole row opens this; put a RowLink in the first column for keyboard and phone users. */
  rowHref?: (row: T) => string
  /** Shown inside the panel instead of rows, e.g. a RequestError. */
  error?: React.ReactNode
  /** Shown inside the panel when there are no rows and nothing is filtered. */
  empty?: React.ReactNode
  /** Saved views, as boxed tabs above the table, e.g. status with counts. */
  views?: {
    label: string
    value: string
    options: DataView[]
    onChange: (value: string) => void
  }
  search?: {
    label: string
    placeholder?: string
    value: string
    onChange: (value: string) => void
  }
  filters?: DataFilter<T>[]
  groups?: DataGroup<T>[]
  /** Extra items before the search; buttons use `ToolbarButton`. */
  toolbar?: React.ReactNode
  /** Server sorting; leave out to sort loaded rows. */
  sort?: { value: SortingState; onChange: (value: SortingState) => void }
  defaultSort?: SortingState
  /** Server pagination; leave out to page loaded rows. */
  pagination?: {
    page: number
    pageSize: number
    total: number
    /** The server's page count, when it chooses the page size itself. */
    pageCount?: number
    onPageChange: (page: number) => void
    /** Leave out when the server fixes the page size; Rows per page then stays hidden. */
    onPageSizeChange?: (pageSize: number) => void
  }
  pageSizes?: number[]
  /** Cursor paging for APIs without a total: every loaded row shows, and the footer offers the next batch. */
  loadMore?: {
    hasMore: boolean
    loading: boolean
    onLoadMore: () => void
    /** Button text, e.g. "Load older". */
    label?: string
    /** Follows the count in the footer, e.g. "newest first". */
    note?: React.ReactNode
  }
  /** Caps the table's height and scrolls it under a sticky header, for long logs. */
  bounded?: boolean
  /** A heading row above a row that starts a new run, such as a configuration change in a log. */
  separator?: (row: T, previous: T | undefined) => React.ReactNode
  /** Server tables say whether the request is filtered, for "N devices match". */
  filtered?: boolean
  onReset?: () => void
  selectable?: boolean
  /** Rows this returns false for show a disabled box and are left out of Select all. */
  canSelect?: (row: T) => boolean
  /** The selected row keys, kept by the page so a server table's selection can span pages. */
  selection?: { value: string[]; onChange: (ids: string[]) => void }
  /**
   * Server tables: offers Select all N matching in the selection bar. The page loads every
   * matching row key into `selection`; `note` replaces the link, e.g. when too many match.
   */
  selectAll?: { count: number; onSelect: () => void; loading?: boolean; note?: React.ReactNode }
  /** Menu items for the selected rows, behind Bulk actions; return null for none. */
  bulkActions?: (context: BulkContext<T>) => React.ReactNode
  /**
   * A list with one thing to do to the selected rows names it on a button of its own,
   * instead of Bulk actions. Phones keep it in a bar at the bottom of the screen.
   */
  bulkAction?: (context: BulkContext<T>) => React.ReactNode
  /** The key of the row that is open beside or over the table. */
  current?: string
  /**
   * Called with the row keys of this page in the order they are drawn, groups included,
   * so a record sheet can step through the rows as they stand.
   */
  onOrder?: (keys: string[]) => void
  /**
   * Adds Export CSV to Bulk actions, saved as `<exportName>-<date>.csv`: every selected row,
   * those of other pages as last loaded. Not with `selectAll`, which selects rows never loaded.
   */
  exportName?: string
  /** Menu items for one row, shown behind a ⋯ button; return null for none. */
  rowActions?: (row: T) => React.ReactNode
  /** The query refreshes on this interval; the footer says so. */
  refreshSeconds?: number
  /** Follows the count in the footer, e.g. rows the default view leaves out and how to show them. */
  note?: React.ReactNode
}

const features = tableFeatures({
  rowSortingFeature,
  sortedRowModel: createSortedRowModel(),
  sortFns: { alphanumeric: sortFn_alphanumeric },
  rowPaginationFeature,
  paginatedRowModel: createPaginatedRowModel(),
  rowSelectionFeature,
  columnVisibilityFeature,
})
const EMPTY: never[] = []
const GROUP_COLUMN = "__group"
const PAGE_SIZES = [25, 50, 100]
/** Select items need a value, so "no grouping" has a name of its own. */
const NO_GROUP = "__none"

function readStored<V>(key: string, fallback: V): V {
  try {
    const raw = localStorage.getItem(key)
    return raw === null ? fallback : (JSON.parse(raw) as V)
  } catch {
    return fallback
  }
}
function writeStored(key: string, value: unknown) {
  try {
    localStorage.setItem(key, JSON.stringify(value))
  } catch {
    // Storage can be blocked; the choice still applies until reload.
  }
}

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" })
/** Groups in name order, or reversed; rows without the value always come last. */
const compareGroups = (a: string, b: string, desc: boolean) =>
  !a || !b ? Number(!a) - Number(!b) : desc ? collator.compare(b, a) : collator.compare(a, b)

const plural = (count: number, [one, many]: [string, string]) =>
  `${count.toLocaleString()} ${count === 1 ? one : many}`

/** The row's own name: the link keyboard and phone users follow. The whole row opens it too. */
export function RowLink({ className, ...props }: LinkProps) {
  return (
    <Link
      data-row-link=""
      className={cn(
        "font-medium text-foreground underline-offset-4 outline-none hover:underline focus-visible:underline",
        "group-data-[slot=data-table-card]/card:after:absolute group-data-[slot=data-table-card]/card:after:inset-0",
        className,
      )}
      {...props}
    />
  )
}

/** A reference to another record: quiet until hovered, and above the row link on phones. */
export function RefLink({ className, ...props }: LinkProps) {
  return (
    <Link
      className={cn(
        "relative z-10 text-muted-foreground underline-offset-4 link-target hover:text-foreground hover:underline",
        className,
      )}
      {...props}
    />
  )
}

function summarize<T>(column: DataColumn<T>, rows: T[]): React.ReactNode {
  if (!column.summary) return null
  if (typeof column.summary === "function") return column.summary(rows)
  if (column.summary === "count") return rows.length.toLocaleString()
  const values = rows
    .map((row) => Number(column.value?.(row)))
    .filter(Number.isFinite)
  if (!values.length) return "—"
  const sum = values.reduce((total, value) => total + value, 0)
  return column.summary === "sum"
    ? formatNumber(sum)
    : formatNumber(sum / values.length, 2)
}

function toCsv<T>(columns: DataColumn<T>[], rows: T[]) {
  const exported = columns.filter((column) => column.value)
  return [
    exported.map((column) => csvCell(column.header)).join(","),
    ...rows.map((row) =>
      exported.map((column) => csvCell(column.value!(row))).join(","),
    ),
  ].join("\n")
}

function download(name: string, csv: string) {
  const url = URL.createObjectURL(new Blob([csv], { type: "text/csv" }))
  const link = Object.assign(document.createElement("a"), {
    href: url,
    download: `${name}-${new Date().toISOString().slice(0, 10)}.csv`,
  })
  link.click()
  URL.revokeObjectURL(url)
}

/** Saves rows as `<name>-<date>.csv`, one column for each that has a `value`, as a table's own export does. */
export function exportRows<T>(name: string, columns: DataColumn<T>[], rows: T[]) {
  download(name, toCsv(columns, rows))
}

/**
 * Filament's table structure on TanStack Table. Saved views are boxed tabs above one
 * Panel, which holds, from the top: the toolbar (Bulk actions and Group by on the left;
 * search, filters and columns on the right), the active filters, the selection, the
 * rows, and a footer with the count, rows per page and pages.
 */
export function DataTable<T extends RowData>(props: DataTableProps<T>) {
  const {
    id,
    label,
    noun,
    rows,
    rowKey,
    columns,
    rowHref,
    views,
    search,
    filters = [],
    groups = [],
    sort,
    defaultSort = [],
    pagination,
    pageSizes = PAGE_SIZES,
    loadMore,
    bounded = false,
    separator,
    selectable = false,
    bulkActions,
    bulkAction,
    exportName,
    rowActions,
  } = props
  const navigate = useNavigate()
  // One layout in the DOM at a time: a table on wide screens, cards on phones.
  const phone = useIsMobile()
  const storageKey = `iot-table:${id}`
  const spec = React.useMemo(
    () => new Map(columns.map((column) => [column.id, column])),
    [columns],
  )

  // Client tables filter here; server tables receive rows the request already filtered.
  const searchValue = search?.value.trim().toLowerCase() ?? ""
  const activeFilters = filters.filter((filter) => filter.value.length > 0)
  const processed = React.useMemo(() => {
    if (!rows) return undefined
    let result = rows
    const searchable = columns.filter((column) => column.searchable && column.value)
    // Pages that search fields outside the columns filter the rows themselves.
    if (!pagination && searchValue && searchable.length) {
      result = result.filter((row) =>
        searchable.some((column) =>
          String(column.value!(row) ?? "").toLowerCase().includes(searchValue),
        ),
      )
    }
    for (const filter of activeFilters) {
      if (filter.match) result = result.filter((row) => filter.match!(row, filter.value))
    }
    return result
    // activeFilters is derived from filters each render; its values are what matter.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [rows, pagination, searchValue, columns, JSON.stringify(activeFilters.map((f) => [f.id, f.value]))])
  const filtered = props.filtered ?? Boolean(searchValue || activeFilters.length)

  const [groupId, setGroupId] = React.useState<string>(() =>
    readStored(`${storageKey}:group`, ""),
  )
  const group = groups.find((option) => option.id === groupId)
  const [groupDesc, setGroupDesc] = React.useState<boolean>(() =>
    readStored(`${storageKey}:group-desc`, false),
  )
  const [collapsed, setCollapsed] = React.useState<Set<string>>(new Set())

  // Client tables sort by the group first so a group never splits across pages;
  // server tables group the page they receive.
  const [clientSort, setClientSort] = React.useState<SortingState>(defaultSort)
  const userSort = sort?.value ?? clientSort
  const sorting: SortingState =
    group && !sort ? [{ id: GROUP_COLUMN, desc: groupDesc }, ...userSort] : userSort
  const onSortingChange = (updater: Updater<SortingState>) => {
    const next = functionalUpdate(updater, sorting).filter((s) => s.id !== GROUP_COLUMN)
    if (sort) sort.onChange(next)
    else setClientSort(next)
  }

  const [clientPage, setClientPage] = React.useState<PaginationState>({
    pageIndex: 0,
    pageSize: readStored(`${storageKey}:page-size`, pageSizes[0]),
  })
  // Load-more tables show every loaded row on one page.
  const paginationState: PaginationState = pagination
    ? { pageIndex: pagination.page - 1, pageSize: pagination.pageSize }
    : loadMore
      ? { pageIndex: 0, pageSize: Math.max(processed?.length ?? 0, 1) }
      : clientPage
  const onPaginationChange = (updater: Updater<PaginationState>) => {
    const next = functionalUpdate(updater, paginationState)
    if (next.pageSize !== paginationState.pageSize) {
      writeStored(`${storageKey}:page-size`, next.pageSize)
      if (pagination) pagination.onPageSizeChange?.(next.pageSize)
      else setClientPage({ pageIndex: 0, pageSize: next.pageSize })
    } else if (pagination) pagination.onPageChange(next.pageIndex + 1)
    else setClientPage(next)
  }
  // A new search, filter, view or order starts client tables on the first page. Rows
  // changing under the person, as on a refresh or a delete, does not.
  const restartKey = JSON.stringify([searchValue, activeFilters.map((f) => [f.id, f.value]), views?.value, sorting])
  React.useEffect(() => {
    if (!pagination) setClientPage((page) => ({ ...page, pageIndex: 0 }))
  }, [pagination, restartKey])
  // Unless their page is gone: then the last one there is.
  const lastPage = processed && Math.max(Math.ceil(processed.length / clientPage.pageSize) - 1, 0)
  React.useEffect(() => {
    if (lastPage !== undefined && clientPage.pageIndex > lastPage) setClientPage((page) => ({ ...page, pageIndex: lastPage }))
  }, [lastPage, clientPage.pageIndex])

  const [ownSelection, setOwnSelection] = React.useState<RowSelectionState>({})
  const controlled = props.selection
  const rowSelection = React.useMemo<RowSelectionState>(
    () => (controlled ? Object.fromEntries(controlled.value.map((key) => [key, true])) : ownSelection),
    [controlled, ownSelection],
  )
  const setRowSelection = (updater: Updater<RowSelectionState>) => {
    if (!controlled) return setOwnSelection(updater)
    const next = functionalUpdate(updater, rowSelection)
    const ids = Object.keys(next).filter((key) => next[key])
    if (ids.length !== controlled.value.length || ids.some((key) => !rowSelection[key])) controlled.onChange(ids)
  }
  // Client tables drop selected rows that no longer exist, such as after a bulk delete.
  React.useEffect(() => {
    if (pagination || !processed) return
    const ids = new Set(processed.map((row) => rowKey(row)))
    setRowSelection((current) => {
      const kept = Object.entries(current).filter(([key]) => ids.has(key))
      return kept.length === Object.keys(current).length ? current : Object.fromEntries(kept)
    })
    // rowKey is a pure accessor; the rows are what change.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pagination, processed])
  const [columnVisibility, setColumnVisibility] = React.useState<ColumnVisibilityState>(() =>
    readStored(
      `${storageKey}:columns`,
      Object.fromEntries(columns.filter((c) => c.hidden).map((c) => [c.id, false])),
    ),
  )
  const onColumnVisibilityChange = (updater: Updater<ColumnVisibilityState>) => {
    setColumnVisibility((current) => {
      const next = functionalUpdate(updater, current)
      writeStored(`${storageKey}:columns`, next)
      return next
    })
  }

  const definitions = React.useMemo(() => {
    const helper = createColumnHelper<typeof features, T>()
    const groupColumn = helper.accessor((row: T): unknown => group?.value(row) || undefined, {
      id: GROUP_COLUMN,
      enableHiding: false,
      sortFn: (a, b) => collator.compare(String(a.getValue(GROUP_COLUMN)), String(b.getValue(GROUP_COLUMN))),
      sortUndefined: "last",
    })
    return [groupColumn, ...columns.map((column, index) =>
      helper.accessor((row: T): unknown => column.value?.(row) ?? undefined, {
        id: column.id,
        header: column.header,
        enableSorting: Boolean(column.sortable),
        enableHiding: column.hideable ?? index > 0,
        sortFn: "alphanumeric",
        sortUndefined: "last",
      }),
    )]
  }, [columns, group])

  // A page that sorts its own rows still keeps each group together across pages.
  const data = React.useMemo(() => {
    if (!processed || !group || !sort || pagination) return processed
    return [...processed].sort((a, b) => compareGroups(group.value(a) || "", group.value(b) || "", groupDesc))
  }, [processed, group, sort, pagination, groupDesc])

  const table = useTable({
    features,
    columns: definitions,
    data: data ?? (EMPTY as T[]),
    getRowId: (row: T) => rowKey(row),
    state: {
      sorting,
      pagination: paginationState,
      rowSelection,
      columnVisibility: { ...columnVisibility, [GROUP_COLUMN]: false },
    },
    onSortingChange,
    onPaginationChange,
    onRowSelectionChange: setRowSelection,
    onColumnVisibilityChange,
    manualSorting: Boolean(sort),
    manualPagination: Boolean(pagination),
    // The table's own reset goes to the first page on any change of rows.
    autoResetPageIndex: false,
    rowCount: pagination?.pageCount ? undefined : pagination?.total,
    pageCount: pagination?.pageCount,
    enableRowSelection: selectable && props.canSelect ? (row) => props.canSelect!(row.original) : selectable,
    enableSortingRemoval: false,
  })

  const visible = table
    .getVisibleLeafColumns()
    .map((column) => spec.get(column.id))
    .filter((column): column is DataColumn<T> => Boolean(column))
  const pageRows = table.getRowModel().rows
  const total = pagination?.total ?? processed?.length ?? 0
  const selectedIds = Object.keys(rowSelection).filter((key) => rowSelection[key])
  const selectedRows = table.getSelectedRowModel().rows.map((row) => row.original)
  // A selection spans the pages of a server table, which holds one at a time: Export CSV
  // writes the rows of the others as they were last loaded.
  const picked = React.useRef(new Map<string, T>())
  const pickedNow = new Map(selectedRows.map((row) => [rowKey(row), row]))
  for (const [key, row] of picked.current) if (rowSelection[key] && !pickedNow.has(key)) pickedNow.set(key, row)
  picked.current = pickedNow
  const clearSelection = () => table.resetRowSelection(true)
  const hasSummary = visible.some((column) => column.summary)
  const span = visible.length + (selectable ? 1 : 0) + (rowActions ? 1 : 0)
  const reset = () => {
    search?.onChange("")
    filters.forEach((filter) => filter.value.length && filter.onChange([]))
    props.onReset?.()
  }

  const grouped = React.useMemo(() => {
    if (!group) return null
    const buckets = new Map<string, typeof pageRows>()
    for (const row of pageRows) {
      const key = group.value(row.original) || ""
      buckets.set(key, [...(buckets.get(key) ?? []), row])
    }
    return [...buckets.entries()].sort(([a], [b]) => compareGroups(a, b, groupDesc))
  }, [group, groupDesc, pageRows])

  const order = (grouped ? grouped.flatMap(([, rows]) => rows) : pageRows).map((row) => row.id).join("\n")
  const tellOrder = React.useEffectEvent((keys: string[]) => props.onOrder?.(keys))
  React.useEffect(() => tellOrder(order ? order.split("\n") : []), [order])

  // The table's first column and the phone card both select with this box.
  const selectBox = (row: (typeof pageRows)[number], className?: string) => (
    <Checkbox
      className={className}
      aria-label={props.rowLabel ? `Select ${props.rowLabel(row.original)}` : "Select row"}
      checked={row.getIsSelected()}
      disabled={!row.getCanSelect()}
      onClick={(event) => row.getToggleSelectedHandler()(event)}
    />
  )
  const pageChecked = table.getIsAllPageRowsSelected()
    ? true
    : table.getIsSomePageRowsSelected()
      ? "indeterminate"
      : false

  // A group's box selects the rows of it that can be selected.
  const groupBox = (key: string, groupRows: typeof pageRows) => {
    const rowsToSelect = groupRows.filter((row) => row.getCanSelect())
    const chosen = rowsToSelect.filter((row) => row.getIsSelected()).length
    return (
      <Checkbox
        aria-label={`Select ${key || `no ${group!.label.toLowerCase()}`}`}
        disabled={!rowsToSelect.length}
        checked={chosen === 0 ? false : chosen === rowsToSelect.length ? true : "indeterminate"}
        onCheckedChange={(value) =>
          setRowSelection((current) => {
            const next = { ...current }
            for (const row of rowsToSelect) {
              if (value === true) next[row.id] = true
              else delete next[row.id]
            }
            return next
          })
        }
      />
    )
  }

  // Rows with nothing to do (rowActions returns null) get no menu button.
  const rowMenu = (row: T, className?: string) => {
    const actions = rowActions?.(row)
    if (!actions) return null
    return (
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            variant="ghost"
            size="icon-sm"
            className={className}
            aria-label={props.rowLabel ? `Actions for ${props.rowLabel(row)}` : "Row actions"}
          >
            <EllipsisIcon />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-48">
          {actions}
        </DropdownMenuContent>
      </DropdownMenu>
    )
  }

  const renderRow = (row: (typeof pageRows)[number]) => {
    const href = rowHref?.(row.original)
    return (
      <TableRow
        key={row.id}
        data-state={row.getIsSelected() ? "selected" : undefined}
        data-current={row.id === props.current || undefined}
        // Selected rows: a tint, and an edge in the accent colour.
        className={cn(
          "data-[state=selected]:bg-accent data-[state=selected]:hover:bg-accent data-[state=selected]:[&>td:first-child]:shadow-[inset_2px_0_0_var(--primary)]",
          "data-current:bg-accent data-current:hover:bg-accent data-current:[&>td:first-child]:shadow-[inset_2px_0_0_var(--primary)]",
          href && "cursor-pointer",
        )}
        onClick={
          href
            ? (event) => {
                const target = event.target as HTMLElement
                if (target.closest("a,button,input,label,[role=checkbox],[role=menuitem]")) return
                if (window.getSelection()?.toString()) return
                if (event.metaKey || event.ctrlKey) window.open(href, "_blank", "noopener")
                else navigate(href)
              }
            : undefined
        }
      >
        {selectable && <TableCell className="w-10 pr-0">{selectBox(row)}</TableCell>}
        {visible.map((column) => (
          <TableCell
            key={column.id}
            className={cn(column.align === "end" && "text-right", column.className)}
          >
            {column.cell(row.original)}
          </TableCell>
        ))}
        {rowActions && (
          <TableCell className="w-10 pl-0 text-right">{rowMenu(row.original)}</TableCell>
        )}
      </TableRow>
    )
  }

  const summaryRow = (rowsForSummary: T[], key: string, caption: string) => (
    <TableRow key={key} className="bg-sunken hover:bg-sunken">
      {selectable && <TableCell />}
      {visible.map((column, index) => (
        <TableCell
          key={column.id}
          className={cn("text-meta font-medium text-muted-foreground", column.align === "end" && "text-right")}
        >
          {column.summary ? summarize(column, rowsForSummary) : index === 0 ? caption : null}
        </TableCell>
      ))}
      {rowActions && <TableCell />}
    </TableRow>
  )

  // A log's heading above the first row of each run; null inside a run.
  const headingBefore = (index: number) =>
    separator?.(pageRows[index].original, pageRows[index - 1]?.original)

  const titleColumn = columns.find((column) => column.mobile === "title") ?? columns[0]
  const badgeColumn = columns.find((column) => column.mobile === "badge")
  const metaColumns = visible.filter(
    (column) =>
      column !== titleColumn && column !== badgeColumn && column.mobile !== "hidden",
  )
  const loading = rows === undefined
  const isEmpty = !loading && !props.error && (processed?.length ?? 0) === 0
  const pageCount = table.getPageCount()
  const hideable = table.getAllLeafColumns().filter((column) => column.getCanHide())

  // The page's items may be null when the viewer can do nothing with the selection.
  const selection = { rows: selectedRows, ids: selectedIds, clear: clearSelection }
  const bulkButton = selectedIds.length ? bulkAction?.(selection) : null
  const bulkItems = selectedIds.length ? bulkActions?.(selection) : null
  const bulkMenu = selectedIds.length > 0 && (Boolean(bulkItems) || exportName) ? (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button size="sm">
          Bulk actions
          <ChevronDownIcon data-icon="inline-end" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-56">
        {bulkItems}
        {exportName && (
          <DropdownMenuItem onSelect={() => download(exportName, toCsv(visible, [...pickedNow.values()]))}>
            <DownloadIcon />
            Export CSV
          </DropdownMenuItem>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  ) : null
  // Which rows this page shows, once there is more than one page.
  const firstRow = paginationState.pageIndex * paginationState.pageSize + 1
  const range = !loadMore && pageCount > 1 && pageRows.length
    ? `${firstRow.toLocaleString()}–${(firstRow + pageRows.length - 1).toLocaleString()} of `
    : ""

  return (
    <div data-slot="data-table" className="flex min-w-0 flex-col gap-3">
      {views && <ViewTabs label={views.label} value={views.value} options={views.options} onChange={views.onChange} />}
      <Panel>
        <Toolbar
          label={label}
          search={search}
          filters={filters}
          groups={groups}
          group={group}
          groupDesc={groupDesc}
          onGroup={(next) => {
            setGroupId(next)
            setCollapsed(new Set())
            writeStored(`${storageKey}:group`, next)
          }}
          onGroupDesc={(desc) => {
            setGroupDesc(desc)
            writeStored(`${storageKey}:group-desc`, desc)
          }}
          columns={(props.gallery ? [] : hideable).map((column) => ({
            id: column.id,
            header: spec.get(column.id)?.header ?? column.id,
            visible: column.getIsVisible(),
            toggle: (value: boolean) => column.toggleVisibility(value),
          }))}
          // Phones and a gallery have no column headers to sort by, so the toolbar offers a menu instead.
          sorting={
            phone || props.gallery
              ? {
                  columns: (props.gallery ? columns : visible).filter((column) => column.sortable),
                  value: userSort[0],
                  onChange: (column, desc) => onSortingChange([{ id: column, desc }]),
                }
              : undefined
          }
          bulk={phone ? null : (bulkButton ?? bulkMenu)}
          extra={props.toolbar}
          phone={phone}
          // The same reset as the active filters row: pages clear their URL state in one step.
          onReset={reset}
        />
        <ActiveFilters filters={filters} onReset={reset} className="border-b px-3 py-1.5" />
        {selectedIds.length > 0 && (
          <div
            data-slot="data-table-bulk"
            className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b bg-accent px-3 py-1.5 text-body text-accent-foreground"
          >
            <span className="font-medium">{plural(selectedIds.length, noun)} selected</span>
            <div className="ml-auto flex flex-wrap items-center gap-x-4 gap-y-1">
              {!pagination && selectedIds.length < total && (
                <Button variant="link" size="sm" className="h-6 p-0 text-accent-text" onClick={() => table.toggleAllRowsSelected(true)}>
                  Select all {total.toLocaleString()}
                </Button>
              )}
              {pagination && props.selectAll && selectedIds.length < props.selectAll.count && (
                props.selectAll.note ?? (
                  <Button
                    variant="link"
                    size="sm"
                    className="h-6 p-0 text-accent-text"
                    disabled={props.selectAll.loading}
                    onClick={props.selectAll.onSelect}
                  >
                    {props.selectAll.loading ? "Selecting…" : `Select all ${props.selectAll.count.toLocaleString()} matching`}
                  </Button>
                )
              )}
              <Button variant="link" size="sm" className="h-6 p-0 text-accent-text" onClick={clearSelection}>
                Clear selection
              </Button>
              {phone && bulkMenu}
            </div>
          </div>
        )}
        {props.error ? (
          <div className="p-4">{props.error}</div>
        ) : isEmpty ? (
          filtered ? (
            <EmptyState
              inset
              icon={<SearchXIcon />}
              title={`No matching ${noun[1]}`}
              description="Try another search, or clear the filters."
              action={
                <Button variant="outline" size="sm" onClick={reset}>
                  Clear filters
                </Button>
              }
            />
          ) : (
            (props.empty ?? <EmptyState inset title={`No ${noun[1]} yet`} />)
          )
        ) : (
          props.gallery ? (
            <ul
              aria-label={label}
              data-slot="data-table-gallery"
              className="grid grid-cols-[repeat(auto-fill,minmax(min(100%,17rem),1fr))] gap-3 p-3"
              onKeyDown={stepRows}
            >
              {loading
                ? Array.from({ length: 4 }, (_, index) => (
                    <li key={index}>
                      <Skeleton className="aspect-4/3 w-full" />
                    </li>
                  ))
                : pageRows.map((row) => (
                    <li
                      key={row.id}
                      data-slot="data-table-card"
                      className="group/card relative flex min-w-0 flex-col rounded-box border transition-colors duration-100 hover:border-foreground/25 has-[[data-row-link]:focus-visible]:ring-2 has-[[data-row-link]:focus-visible]:ring-ring"
                    >
                      {props.gallery!(row.original)}
                      {rowMenu(row.original, "absolute right-1.5 bottom-1.5 z-10")}
                    </li>
                  ))}
            </ul>
          ) : !phone ? (
            <div
              className={cn(
                // The first and last cells line up with the toolbar's edges.
                "[&_tr>*:first-child]:pl-3 [&_tr>*:last-child]:pr-3",
                bounded &&
                  "[&>[data-slot=table-container]]:max-h-[min(32rem,70vh)] [&>[data-slot=table-container]]:overflow-y-auto",
              )}
            >
              <Table aria-label={label} onKeyDown={stepRows}>
                <TableHeader
                  className={cn(
                    "bg-sunken",
                    // Collapsed borders stay behind when the header sticks, so the cells draw the rule.
                    bounded && "sticky top-0 z-10 [&_th]:bg-sunken [&_th]:shadow-[inset_0_-1px_0_var(--border)]",
                  )}
                >
                  <TableRow className="hover:bg-transparent">
                    {selectable && (
                      <TableHead className="w-10 pr-0">
                        <Checkbox
                          aria-label="Select all rows on this page"
                          disabled={loading}
                          checked={pageChecked}
                          onCheckedChange={(value) => table.toggleAllPageRowsSelected(value === true)}
                        />
                      </TableHead>
                    )}
                    {visible.map((column) => {
                      const state = table.getColumn(column.id)
                      const direction = state?.getIsSorted()
                      return (
                        <TableHead
                          key={column.id}
                          aria-sort={
                            direction === "asc" ? "ascending" : direction === "desc" ? "descending" : undefined
                          }
                          className={cn("text-meta font-medium text-muted-foreground", column.align === "end" && "text-right")}
                        >
                          {column.sortable && state ? (
                            <button
                              type="button"
                              className={cn(
                                "-mx-1 inline-flex items-center gap-1 rounded-sm px-1 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none",
                                direction && "text-foreground",
                              )}
                              onClick={() => state.toggleSorting(direction === "asc")}
                            >
                              {column.header}
                              {direction === "asc" ? (
                                <ArrowUpIcon className="size-3.5" aria-hidden />
                              ) : direction === "desc" ? (
                                <ArrowDownIcon className="size-3.5" aria-hidden />
                              ) : (
                                <ArrowUpDownIcon className="size-3.5 opacity-50" aria-hidden />
                              )}
                            </button>
                          ) : column.headerHidden ? (
                            <span className="sr-only">{column.header}</span>
                          ) : (
                            column.header
                          )}
                        </TableHead>
                      )
                    })}
                    {rowActions && (
                      <TableHead className="w-10">
                        <span className="sr-only">Actions</span>
                      </TableHead>
                    )}
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {loading
                    ? Array.from({ length: 5 }, (_, index) => (
                        <TableRow key={index} className="hover:bg-transparent">
                          {Array.from({ length: span }, (_, cell) => (
                            <TableCell key={cell}>
                              <Skeleton className="h-4 w-full max-w-40" />
                            </TableCell>
                          ))}
                        </TableRow>
                      ))
                    : grouped
                      ? grouped.flatMap(([key, groupRows]) => {
                          const open = !collapsed.has(key)
                          const toggle = () =>
                            setCollapsed((current) => {
                              const next = new Set(current)
                              if (next.has(key)) next.delete(key)
                              else next.add(key)
                              return next
                            })
                          return [
                            <TableRow key={`group:${key}`} data-slot="data-table-group" className="bg-muted/60 hover:bg-muted/60">
                              {selectable && <TableCell className="w-10 pr-0">{groupBox(key, groupRows)}</TableCell>}
                              <TableCell colSpan={selectable ? span - 1 : span}>
                                <span className="flex items-center gap-2">
                                  <button
                                    type="button"
                                    aria-expanded={open}
                                    onClick={toggle}
                                    className="inline-flex min-h-6 items-center gap-2 rounded-sm text-body focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                                  >
                                    <ChevronDownIcon
                                      aria-hidden
                                      className={cn("size-4 text-muted-foreground transition-transform", !open && "-rotate-90")}
                                    />
                                    <span className="text-muted-foreground">{group!.label}:</span>{" "}
                                    <span className="font-semibold">{key || `No ${group!.label.toLowerCase()}`}</span>{" "}
                                    <span className="text-meta text-muted-foreground">{plural(groupRows.length, noun)}</span>
                                  </button>
                                  {group!.note && (
                                    <span className="text-meta">{group!.note(groupRows.map((row) => row.original))}</span>
                                  )}
                                </span>
                              </TableCell>
                            </TableRow>,
                            ...(open ? groupRows.map(renderRow) : []),
                            ...(open && hasSummary
                              ? [summaryRow(groupRows.map((r) => r.original), `summary:${key}`, "Subtotal")]
                              : []),
                          ]
                        })
                      : pageRows.flatMap((row, index) => {
                          const heading = headingBefore(index)
                          return heading
                            ? [
                                <TableRow
                                  key={`separator:${row.id}`}
                                  data-slot="data-table-separator"
                                  className="bg-background hover:bg-background"
                                >
                                  <TableCell
                                    colSpan={span}
                                    className="py-1.5 text-meta font-medium text-muted-foreground"
                                  >
                                    {heading}
                                  </TableCell>
                                </TableRow>,
                                renderRow(row),
                              ]
                            : [renderRow(row)]
                        })}
                  {!loading && hasSummary && (!grouped || grouped.length > 1) &&
                    summaryRow(pageRows.map((row) => row.original), "summary", pageCount > 1 ? "This page" : "Total")}
                </TableBody>
              </Table>
            </div>
          ) : (
            <>
            {selectable && !loading && pageRows.length > 0 && (
              <label
                data-slot="data-table-select-all"
                className="flex items-center gap-3 border-b bg-sunken px-3 py-2 text-meta text-muted-foreground"
              >
                <Checkbox
                  checked={pageChecked}
                  onCheckedChange={(value) => table.toggleAllPageRowsSelected(value === true)}
                />
                {pageCount > 1 ? "Select all on this page" : "Select all"}
              </label>
            )}
            <ul aria-label={label} className="divide-y" onKeyDown={stepRows}>
              {loading
                ? Array.from({ length: 3 }, (_, index) => (
                    <li key={index} className="flex flex-col gap-2 px-3 py-3">
                      <Skeleton className="h-4 w-2/3" />
                      <Skeleton className="h-3 w-1/2" />
                    </li>
                  ))
                : pageRows.flatMap((row, index) => {
                    const heading = headingBefore(index)
                    const card = (
                      <li
                        key={row.id}
                        data-slot="data-table-card"
                        data-state={row.getIsSelected() ? "selected" : undefined}
                        // With large text the content takes a line of its own rather than shrinking to nothing.
                        className="group/card relative flex min-h-11.5 min-w-0 flex-wrap items-start gap-3 px-3 py-3 data-[state=selected]:bg-accent has-[[data-row-link]:focus-visible]:ring-2 has-[[data-row-link]:focus-visible]:ring-ring has-[[data-row-link]:focus-visible]:ring-inset"
                      >
                        {/* Above the stretched row link, so tapping them does not open the row. */}
                        {selectable && selectBox(row, "relative z-10 mt-0.5")}
                        <div className="flex min-w-0 grow basis-40 flex-col gap-1">
                          {/* The status sits under the title on every card, so cards line up and long names keep their room. */}
                          <div className="min-w-0">{titleColumn?.cell(row.original)}</div>
                          {badgeColumn && <div className="min-w-0">{badgeColumn.cell(row.original)}</div>}
                          {metaColumns.length > 0 && (
                            <p className="flex min-w-0 flex-wrap gap-x-3 gap-y-0.5 text-meta text-muted-foreground">
                              {metaColumns.map((column) => {
                                // A column with an empty value prints no "Header" line of its own.
                                const value = column.value?.(row.original)
                                if (column.value && (value === null || value === undefined || value === "")) return null
                                // The value truncates on its own, so a long code keeps its start beside the label.
                                return (
                                  <span key={column.id} className="flex max-w-full min-w-0 items-baseline gap-1">
                                    <span className={column.headerHidden ? "sr-only" : "shrink-0"}>{column.header}</span>{" "}
                                    <span className="min-w-0 truncate">{column.cell(row.original)}</span>
                                  </span>
                                )
                              })}
                            </p>
                          )}
                        </div>
                        {rowMenu(row.original, "relative z-10 -my-1 -mr-2 shrink-0")}
                      </li>
                    )
                    return heading
                      ? [
                          <li
                            key={`separator:${row.id}`}
                            data-slot="data-table-separator"
                            className="bg-background px-3 py-1.5 text-meta font-medium text-muted-foreground"
                          >
                            {heading}
                          </li>,
                          card,
                        ]
                      : [card]
                  })}
            </ul>
            </>
          )
        )}
        <PanelFooter className="px-3">
          <span className="flex flex-wrap items-center gap-x-2">
            <span role="status">
              {loading ? "Loading…" : `${range}${plural(total, noun)}${filtered ? " match" : ""}`}
              {!loading && loadMore?.note ? <> · {loadMore.note}</> : null}
            </span>
            {props.note && !loading && <span>· {props.note}</span>}
            {props.refreshSeconds && !loading && (
              <span>· updates every {props.refreshSeconds} seconds</span>
            )}
            {grouped && pagination && pageCount > 1 && <span>· groups cover this page only</span>}
          </span>
          {loadMore ? (
            !loading &&
            loadMore.hasMore && (
              <Button variant="outline" size="sm" disabled={loadMore.loading} onClick={loadMore.onLoadMore}>
                {loadMore.loading ? "Loading…" : (loadMore.label ?? "Load more")}
              </Button>
            )
          ) : !loading && total > 0 && (
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
              {total > pageSizes[0] && (!pagination || pagination.onPageSizeChange) && (
                  <Select
                    value={String(paginationState.pageSize)}
                    onValueChange={(value) => table.setPageSize(Number(value))}
                  >
                    <SelectTrigger size="sm" className="h-7" aria-label="Rows per page">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {pageSizes.map((size) => (
                        <SelectItem key={size} value={String(size)}>
                          {size} per page
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
              )}
              <Pager
                page={paginationState.pageIndex + 1}
                pageCount={pageCount}
                label={`${label} pages`}
                onPageChange={(next) => table.setPageIndex(next - 1)}
              />
            </div>
          )}
        </PanelFooter>
      </Panel>
      {phone && bulkButton && (
        <div
          ref={keepToastsAbove}
          data-sticky-bar=""
          className="sticky bottom-0 z-20 -mx-4 border-t bg-background px-4 py-3 [&>[data-slot=button]]:w-full"
        >
          {bulkButton}
        </div>
      )}
    </div>
  )
}

/** The filters that narrow a list, each with a cross, and **Clear all**. Nothing when there is none. */
export function ActiveFilters<T>({ filters, onReset, className }: { filters: DataFilter<T>[]; onReset?: () => void; className?: string }) {
  const active = filters.filter((filter) => filter.value.length > 0)
  if (!active.length) return null
  return (
    <div className={cn("flex items-start gap-3", className)}>
      <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2" aria-label="Active filters" role="group">
        <span className="text-meta text-muted-foreground max-md:sr-only">Active filters</span>
        {active.map((filter) => (
          <span
            key={filter.id}
            className="inline-flex h-6 max-w-full items-center gap-1 rounded-md bg-sunken pr-0.5 pl-2 text-meta ring-1 ring-border ring-inset max-md:h-7"
          >
            <span className="truncate">
              {filter.label}:{" "}
              {filter.value
                .map((value) => filter.options.find((o) => o.value === value)?.label ?? value)
                .join(", ")}
            </span>
            <button
              type="button"
              aria-label={`Remove ${filter.label} filter`}
              // Phones: the hit area grows to 44 px around the small cross.
              className="relative grid size-6 shrink-0 place-items-center rounded-sm text-muted-foreground after:absolute hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none max-md:after:-inset-2.5"
              onClick={() => filter.onChange([])}
            >
              <XIcon className="size-3.5" />
            </button>
          </span>
        ))}
      </div>
      {onReset && (
        <Button variant="link" size="sm" className="h-6 shrink-0 p-0 max-md:h-7" onClick={onReset}>
          Clear all
        </Button>
      )}
    </div>
  )
}

/** A list's filters in a bottom sheet: behind **Filters**, or with `icon` behind its icon in a phone's header. */
export function DataFilterSheet<T>({ label, filters, onReset, icon }: { label: string; filters: DataFilter<T>[]; onReset?: () => void; icon?: boolean }) {
  return (
    <FilterSheet title={`Filter ${label.toLowerCase()}`} count={filters.filter((filter) => filter.value.length > 0).length} onReset={onReset} icon={icon}>
      {filters.map((filter) => (
        <FilterControl key={filter.id} filter={filter} />
      ))}
    </FilterSheet>
  )
}

/** From a row's link, J, K and the up and down arrows move to the next one. */
function stepRows(event: React.KeyboardEvent<HTMLElement>) {
  const forward = event.key === "ArrowDown" || event.key === "j"
  if (!forward && event.key !== "ArrowUp" && event.key !== "k") return
  if (event.metaKey || event.ctrlKey || event.altKey) return
  const links = [...event.currentTarget.querySelectorAll<HTMLElement>("[data-row-link]")]
  const index = links.indexOf(event.target as HTMLElement)
  const next = index < 0 ? undefined : links[index + (forward ? 1 : -1)]
  if (!next) return
  event.preventDefault()
  next.focus()
}

function Toolbar<T>({
  label,
  search,
  filters,
  groups,
  group,
  groupDesc,
  onGroup,
  onGroupDesc,
  columns,
  sorting,
  bulk,
  extra,
  phone = false,
  onReset,
}: {
  label: string
  search: DataTableProps<T>["search"]
  filters: DataFilter<T>[]
  groups: DataGroup<T>[]
  group: DataGroup<T> | undefined
  groupDesc: boolean
  onGroup: (id: string) => void
  onGroupDesc: (desc: boolean) => void
  columns: { id: string; header: string; visible: boolean; toggle: (value: boolean) => void }[]
  sorting?: {
    columns: DataColumn<T>[]
    value: SortingState[number] | undefined
    onChange: (column: string, desc: boolean) => void
  }
  /** The Bulk actions menu, while rows are selected. */
  bulk?: React.ReactNode
  extra?: React.ReactNode
  /** Under 768 px the filters open in a bottom sheet instead of a popover. */
  phone?: boolean
  onReset?: () => void
}) {
  const active = filters.filter((filter) => filter.value.length > 0).length
  const filterTitleId = React.useId()
  const sortedBy = sorting?.columns.find((column) => column.id === sorting.value?.id)
  // Phone cards are never grouped, so phones offer no Group by.
  const grouping = groups.length > 0 && !phone
  // A list with nothing to search, filter or arrange starts with its rows.
  if (!search && !filters.length && !grouping && !columns.length && !sorting?.columns.length && !bulk && !extra) return null
  return (
    <div data-slot="data-table-toolbar" className="flex flex-wrap items-center gap-2 border-b px-3 py-2">
      {bulk}
      {grouping && (
        <>
          <span aria-hidden="true" className="text-meta text-muted-foreground">
            Group by
          </span>
          <Select value={group?.id ?? NO_GROUP} onValueChange={(next) => onGroup(next === NO_GROUP ? "" : next)}>
            <SelectTrigger size="sm" className="min-w-28" aria-label="Group by">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={NO_GROUP}>None</SelectItem>
              {groups.map((option) => (
                <SelectItem key={option.id} value={option.id}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          {group && (
            <Select value={groupDesc ? "desc" : "asc"} onValueChange={(next) => onGroupDesc(next === "desc")}>
              <SelectTrigger size="sm" aria-label="Group order">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="asc">Ascending</SelectItem>
                <SelectItem value="desc">Descending</SelectItem>
              </SelectContent>
            </Select>
          )}
        </>
      )}
      {/* Phones give the search a row of its own, unless only the sort and columns icons would sit under it. */}
      <div className="ml-auto flex flex-wrap items-center gap-2 max-md:w-full max-md:justify-end">
        {!phone && extra}
        {search && (
          <FilterSearch
            label={search.label}
            placeholder={search.placeholder}
            value={search.value}
            onChange={(event) => search.onChange(event.target.value)}
            className={extra || filters.length > 0 ? "max-md:basis-full" : "max-md:grow max-md:basis-40"}
          />
        )}
        {phone && extra}
        {filters.length > 0 && phone && (
          <DataFilterSheet label={label} filters={filters} onReset={onReset} />
        )}
        {filters.length > 0 && !phone && (
          <Popover>
            <PopoverTrigger asChild>
              <ToolbarButton
                icon={<ListFilterIcon />}
                label="Filters"
                name={active ? `Filters, ${active} active` : "Filters"}
                badge={active}
              />
            </PopoverTrigger>
            <PopoverContent align="end" className="w-80 gap-3 p-3" aria-labelledby={`${filterTitleId}-title`}>
              <div className="flex min-h-6 items-center justify-between gap-3">
                <p id={`${filterTitleId}-title`} className="text-heading">Filters</p>
                {active > 0 && (
                  <Button variant="link" size="sm" className="h-6 p-0" onClick={onReset}>
                    Reset
                  </Button>
                )}
              </div>
              {filters.map((filter) => (
                <FilterControl key={filter.id} filter={filter} />
              ))}
            </PopoverContent>
          </Popover>
        )}
        {sorting && sorting.columns.length > 0 && (
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <ToolbarButton
                icon={<ArrowUpDownIcon />}
                label={sortedBy ? `Sort: ${sortedBy.header}` : "Sort"}
                name={
                  sortedBy
                    ? `Sort: ${sortedBy.header}, ${sorting.value?.desc ? "descending" : "ascending"}`
                    : undefined
                }
              />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-48">
              <DropdownMenuLabel>Sort rows by</DropdownMenuLabel>
              <DropdownMenuRadioGroup
                value={sortedBy?.id ?? ""}
                onValueChange={(column) => sorting.onChange(column, false)}
              >
                {sorting.columns.map((column) => (
                  <DropdownMenuRadioItem key={column.id} value={column.id}>
                    {column.header}
                  </DropdownMenuRadioItem>
                ))}
              </DropdownMenuRadioGroup>
              {sortedBy && (
                <>
                  <DropdownMenuSeparator />
                  <DropdownMenuRadioGroup
                    value={sorting.value?.desc ? "desc" : "asc"}
                    onValueChange={(direction) => sorting.onChange(sortedBy.id, direction === "desc")}
                  >
                    <DropdownMenuRadioItem value="asc">Ascending</DropdownMenuRadioItem>
                    <DropdownMenuRadioItem value="desc">Descending</DropdownMenuRadioItem>
                  </DropdownMenuRadioGroup>
                </>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        )}
        {columns.length > 0 && (
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <ToolbarButton icon={<Columns3Icon />} label="Columns" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-48">
              <DropdownMenuLabel>Show columns</DropdownMenuLabel>
              <DropdownMenuSeparator />
              {columns.map((column) => (
                <DropdownMenuCheckboxItem
                  key={column.id}
                  checked={column.visible}
                  onCheckedChange={(value) => column.toggle(value === true)}
                  onSelect={(event) => event.preventDefault()}
                >
                  {column.header}
                </DropdownMenuCheckboxItem>
              ))}
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </div>
    </div>
  )
}

/**
 * A DataTable toolbar button: only the icon shows, with the label in a tooltip and
 * as the accessible name; `name` overrides both when it says more. Children, such
 * as a count, follow the icon; `badge` puts a count on the button's corner instead,
 * and hides at zero. Pages use it for their own `toolbar` buttons too.
 */
export function ToolbarButton({
  icon,
  label,
  name,
  badge,
  children,
  className,
  ...props
}: React.ComponentProps<typeof Button> & {
  icon: React.ReactElement<{ "data-icon"?: string }>
  label: string
  name?: string
  badge?: number
}) {
  // Phones show toolbar icons without frames; the 44 px target stays.
  const phone = useIsMobile()
  const button = (
    <Button variant={phone ? "ghost" : "outline"} size={children ? "sm" : "icon-sm"} aria-label={name ?? label} className={cn(badge && "relative", className)} {...props}>
      {children ? React.cloneElement(icon, { "data-icon": "inline-start" }) : icon}
      {children}
      {badge ? (
        <span className="absolute -top-1.5 -right-1.5 grid min-w-4 place-items-center rounded-full bg-primary px-1 text-micro leading-4 font-semibold text-primary-foreground tabular-nums">
          {badge}
        </span>
      ) : null}
    </Button>
  )
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        {/* A disabled button takes no pointer events, so a wrapper still names it on hover. */}
        {props.disabled ? <span className="inline-flex">{button}</span> : button}
      </TooltipTrigger>
      <TooltipContent>{name ?? label}</TooltipContent>
    </Tooltip>
  )
}

function FilterControl<T>({ filter }: { filter: DataFilter<T> }) {
  const [query, setQuery] = React.useState("")
  const anyLabel = filter.anyLabel ?? `Any ${filter.label.toLowerCase()}`
  const options = React.useMemo(
    () => [{ value: "", label: anyLabel }, ...filter.options],
    [anyLabel, filter.options],
  )
  if (filter.control) return filter.control
  if (filter.multiple) {
    return (
      <SearchableMultiSelect
        label={filter.fieldLabel ?? filter.label}
        values={filter.value}
        options={filter.options}
        onChange={filter.onChange}
        placeholder={anyLabel}
      />
    )
  }
  return (
    <SearchableSelect
      label={filter.fieldLabel ?? filter.label}
      value={filter.value[0] ?? ""}
      options={options.filter((option) =>
        option.label.toLowerCase().includes(query.trim().toLowerCase()),
      )}
      onChange={(value) => filter.onChange(value ? [value] : [])}
      search={query}
      onSearchChange={setQuery}
      selectedLabel={
        filter.value[0]
          ? filter.options.find((option) => option.value === filter.value[0])?.label
          : undefined
      }
      placeholder={anyLabel}
    />
  )
}
