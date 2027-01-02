import { useState, type ReactNode } from "react"
import type { Dashboard } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { DataFilterSheet, type DataFilter, type DataView } from "@iot-os/ui/components/data-table"
import { DropdownMenu, DropdownMenuContent, DropdownMenuTrigger } from "@iot-os/ui/components/dropdown-menu"
import { PageHeader } from "@iot-os/ui/components/page-header"
import { PhoneList, PhoneSelectBar, PhoneSort, usePhoneSearch } from "@iot-os/ui/components/phone-list"
import { Status } from "@iot-os/ui/components/status-mark"
import { useNow } from "@iot-os/ui/hooks/use-now"
import { formatAge } from "@iot-os/ui/lib/format"
import { cn } from "@iot-os/ui/lib/utils"
import { CpuIcon, FileUpIcon, LayoutTemplateIcon, ListChecksIcon, PlusIcon, StarIcon } from "lucide-react"
import { dashboardPath } from "./model"

const SORTS = [
  { value: "viewed", label: "Opened most recently first" },
  { value: "name", label: "Name, A to Z" },
  { value: "updated", label: "Changed most recently first" },
]
const CREATE = [
  { kind: "blank", label: "New dashboard", icon: PlusIcon },
  { kind: "templates", label: "From template…", icon: LayoutTemplateIcon },
  { kind: "profile", label: "From device profile…", icon: CpuIcon },
  { kind: "import", label: "Import JSON…", icon: FileUpIcon },
] as const

/** Dashboards at phone width (spec 056, US6): the starred ones first, then the others. */
export function PhoneLibrary({
  org,
  loading,
  rows,
  views,
  search,
  filters,
  filtered,
  onReset,
  sort,
  error,
  empty,
  note,
  onStar,
  onCreate,
  actions,
}: {
  org: string
  loading: boolean
  /** In the order that was chosen; the starred ones are moved up here. */
  rows: Dashboard[]
  views: { label: string; value: string; options: DataView[]; onChange: (value: string) => void }
  search: { label: string; placeholder?: string; value: string; onChange: (value: string) => void }
  filters: DataFilter<Dashboard>[]
  filtered: boolean
  onReset: () => void
  sort: { value: string; onChange: (value: string) => void }
  error?: ReactNode
  empty: ReactNode
  note?: ReactNode
  onStar: (dashboard: Dashboard) => Promise<void>
  /** Left out for a person who may not create dashboards. */
  onCreate?: (kind: (typeof CREATE)[number]["kind"]) => void
  /** The menu entries for what is selected. */
  actions: (chosen: Dashboard[]) => ReactNode
}) {
  const now = useNow()
  const [selecting, setSelecting] = useState(false)
  const [selected, setSelected] = useState<string[]>([])
  const finding = usePhoneSearch(search)
  // A filter may hide a row that was ticked: only what is on the screen counts.
  const chosen = rows.filter((row) => selected.includes(row.uuid))
  const starred = rows.filter((row) => row.starred)
  // One heading over every row, or over none of them, would say nothing.
  const split = starred.length > 0 && starred.length < rows.length
  return (
    <>
      {selecting ? (
        <PhoneSelectBar
          count={chosen.length}
          onStop={() => {
            setSelecting(false)
            setSelected([])
          }}
        >
          <Button variant="ghost" size="sm" disabled={!rows.length} onClick={() => setSelected(chosen.length === rows.length ? [] : rows.map((row) => row.uuid))}>
            {chosen.length === rows.length && rows.length > 0 ? "Clear" : `Select all ${rows.length.toLocaleString()}`}
          </Button>
        </PhoneSelectBar>
      ) : (
        <PageHeader
          title="Dashboards"
          phoneAction={false}
          phoneTools={
            <>
              {finding.button}
              <DataFilterSheet icon label="Dashboards" filters={filters} onReset={onReset} />
            </>
          }
          actions={
            <>
              {onCreate &&
                CREATE.map(({ kind, label, icon: Icon }) => (
                  <Button key={kind} variant="ghost" size="sm" onClick={() => onCreate(kind)}>
                    <Icon data-icon="inline-start" />
                    {label}
                  </Button>
                ))}
              <Button variant="ghost" size="sm" disabled={!rows.length} onClick={() => setSelecting(true)}>
                <ListChecksIcon data-icon="inline-start" />
                Select
              </Button>
              <PhoneSort label="dashboards" value={sort.value} options={SORTS} onChange={sort.onChange} />
            </>
          }
        >
          {finding.field || null}
        </PageHeader>
      )}
      <div className="flex min-w-0 flex-1 flex-col gap-3 px-4 pt-1 pb-4">
        <PhoneList
          label="Dashboards"
          noun={["dashboard", "dashboards"]}
          views={views}
          filters={filters}
          filtered={filtered}
          onReset={onReset}
          error={error}
          sections={
            loading
              ? [{ id: "all", rows: undefined }]
              : split
                ? [
                    { id: "starred", title: "Starred", rows: starred },
                    { id: "others", title: "Other dashboards", rows: rows.filter((row) => !row.starred) },
                  ]
                : [{ id: "all", rows }]
          }
          rowKey={(row) => row.uuid}
          rowHref={(row) => dashboardPath(org, row.uuid)}
          row={(row) => ({
            title: row.name,
            badge: row.archived_at && <Status value="archived" className="shrink-0 text-meta" />,
            lines: [
              null,
              [
                row.last_viewed_at ? `Opened ${formatAge(row.last_viewed_at, now)} ago` : "Not opened yet",
                row.folder,
                row.access === "restricted" && "Restricted",
              ]
                .filter(Boolean)
                .join(" · "),
            ],
            end: (
              <Button variant="ghost" size="icon-sm" aria-label={`Star ${row.name}`} aria-pressed={row.starred} onClick={() => void onStar(row)}>
                <StarIcon className={cn(row.starred && "fill-current text-warning")} />
              </Button>
            ),
          })}
          selecting={selecting}
          selection={{ value: selected, onChange: setSelected }}
          empty={empty}
          action={
            selecting &&
            chosen.length > 0 && (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button className="w-full">
                    Actions for {chosen.length.toLocaleString()} {chosen.length === 1 ? "dashboard" : "dashboards"}
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent side="top" className="w-(--radix-dropdown-menu-trigger-width) **:[[role=menuitem]]:min-h-11">
                  {actions(chosen)}
                </DropdownMenuContent>
              </DropdownMenu>
            )
          }
        >
          {note && !selecting && rows.length > 0 && <p className="text-meta text-muted-foreground">{note}</p>}
        </PhoneList>
      </div>
    </>
  )
}
