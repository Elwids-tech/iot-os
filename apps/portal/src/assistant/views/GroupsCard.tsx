import { useId, useMemo, useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { ChevronDownIcon, ChevronRightIcon, EllipsisIcon } from "lucide-react"
import type { AssistantGroupsDefinition, GroupFigures, OpenedGroup } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { ColorMark } from "@iot-os/ui/components/color-mark"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@iot-os/ui/components/dropdown-menu"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { SegmentedControl, SegmentedControlItem } from "@iot-os/ui/components/segmented-control"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@iot-os/ui/components/table"
import { WidgetBody, WidgetCard, WidgetHeader, WidgetSubtitle, WidgetTitle } from "@iot-os/ui/components/widget-card"
import { cn } from "@iot-os/ui/lib/utils"
import { RequestError } from "../../components/forms"
import { fileName, saveFile, toCsv } from "../../dashboards/model"
import { telemetryRequest } from "../../dashboards/requests"
import { devicePath } from "../../devices/shared"
import { api } from "../../lib/api"
import { Bar, PartsChart } from "../../reports/pages/charts"
import { useAssistant } from "../session"
import {
  changeText,
  daysLabel,
  figureLabel,
  groupRows,
  groupsCsv,
  groupsQuery,
  partsOf,
  remarksOf,
  scaleOf,
  sizeOf,
  valueText,
  type Draw,
  type Row,
} from "./groups"
import type { GroupsView } from "./model"

/**
 * Figures by place, profile, tag or device, below the answer that worked them out (spec 046
 * US8). It reads them again as the person who looks. A group opens to its devices.
 */
export default function GroupsCard({ view }: { view: GroupsView }) {
  const title = useId()
  if (view.definition) return <Shown view={view} definition={view.definition} title={title} />
  return (
    <WidgetCard aria-labelledby={title}>
      <WidgetHeader>
        <WidgetTitle id={title} className="whitespace-normal">{view.title}</WidgetTitle>
      </WidgetHeader>
      <WidgetBody>
        <p className="text-meta text-muted-foreground">It can’t be shown: a place or device it uses is gone, or you can’t open it now.</p>
      </WidgetBody>
    </WidgetCard>
  )
}

function useGroups(view: GroupsView, definition: AssistantGroupsDefinition, opened?: OpenedGroup) {
  const { org } = useAssistant()
  return useQuery({
    queryKey: ["assistant-groups", org, view.id, opened ?? null],
    queryFn: ({ signal }) => telemetryRequest(signal, () => api.groupFigures(org, groupsQuery(definition, view.period, opened), signal)),
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    retry: 1,
  })
}

function Shown({ view, definition, title }: { view: GroupsView; definition: AssistantGroupsDefinition; title: string }) {
  const answer = useGroups(view, definition)
  const [chosen, setChosen] = useState<Draw>(definition.draw)
  const rows = useMemo(() => (answer.data ? groupRows(answer.data) : []), [answer.data])
  const parts = useMemo(() => (answer.data ? partsOf(answer.data, rows) : null), [answer.data, rows])
  // A doughnut is only of the parts of one whole.
  const draw = chosen === "doughnut" && answer.data && !parts ? "bars" : chosen
  const remarks = answer.data ? remarksOf(answer.data) : []
  const { period } = view
  const of = [figureLabel(definition.figure, definition.limit), ...(answer.data?.readings ?? [])].join(" · ")
  const old = !definition.timed && Date.now() - Date.parse(view.created_at) > 600000

  return (
    <WidgetCard aria-labelledby={title} className="w-full">
      <WidgetHeader>
        <div className="min-w-0 flex-1 py-1">
          <WidgetTitle id={title} className="whitespace-normal">{view.title}</WidgetTitle>
          <WidgetSubtitle className="whitespace-normal">{of}</WidgetSubtitle>
          {definition.timed && "from" in period && answer.data && <WidgetSubtitle className="whitespace-normal">{daysLabel(period.from, period.to, answer.data.timezone)}</WidgetSubtitle>}
        </div>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="ghost" size="icon-sm" aria-label={`Actions for ${view.title}`}>
              <EllipsisIcon />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-56">
            <DropdownMenuItem onSelect={() => void answer.refetch()}>Read again</DropdownMenuItem>
            <DropdownMenuItem
              disabled={!answer.data}
              onSelect={() => answer.data && saveFile(`${fileName(view.title)}.csv`, "\ufeff" + toCsv(groupsCsv(answer.data, rows)), "text/csv;charset=utf-8")}
            >
              Download table (CSV)
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </WidgetHeader>
      {answer.error ? (
        <div className="p-3">
          <RequestError error={answer.error}>
            <Button size="sm" variant="outline" onClick={() => void answer.refetch()}>
              Try again
            </Button>
          </RequestError>
        </div>
      ) : !answer.data ? (
        <Skeleton className="m-3 h-40" />
      ) : (
        <>
          <div className="px-3 pt-1.5">
            <SegmentedControl aria-label={`How to show ${view.title}`} value={draw} onValueChange={(next) => setChosen(next as Draw)}>
              <SegmentedControlItem value="bars">Bars</SegmentedControlItem>
              {parts && <SegmentedControlItem value="doughnut">Doughnut</SegmentedControlItem>}
              <SegmentedControlItem value="table">Table</SegmentedControlItem>
            </SegmentedControl>
          </div>
          {old && (
            <p role="status" className="px-3 pt-1.5 text-meta text-muted-foreground">
              This is how it is now. The answer above was written <RelativeTime at={view.created_at} /> ago.
            </p>
          )}
          {definition.compared && (
            <ul className="flex flex-wrap gap-x-5 gap-y-1 px-3 pt-2 text-meta text-muted-foreground">
              {draw === "bars" && (
                <li className="flex items-center gap-1.5">
                  <ColorMark className="bg-series-1" />
                  This period
                </li>
              )}
              <li className="flex items-center gap-1.5">
                {draw === "bars" && <ColorMark className="border border-muted-foreground bg-muted" />}
                {draw === "bars" ? "" : "Compared with "}
                {daysLabel(definition.compared.from, definition.compared.to, answer.data.timezone)}
              </li>
            </ul>
          )}
          <WidgetBody className="flex-none">
            {rows.length === 0 ? (
              <p className="py-6 text-center text-muted-foreground">There is nothing in these groups.</p>
            ) : draw === "table" ? (
              <Figures view={view} definition={definition} answer={answer.data} rows={rows} texts={parts?.texts} />
            ) : (
              <>
                {draw === "doughnut" && parts && (
                  <PartsChart
                    ring
                    parts={parts.parts}
                    whole={valueText(answer.data.together!, answer.data.unit)}
                    of={figureLabel(definition.figure, definition.limit)}
                    described={`${view.title}: ${parts.parts.map((part) => `${part.name} ${part.text}`).join(", ")}`}
                    className="mx-auto h-72 w-full max-w-96"
                  />
                )}
                <Bars view={view} definition={definition} answer={answer.data} rows={rows} texts={draw === "doughnut" ? parts?.texts : undefined} />
              </>
            )}
          </WidgetBody>
          {(remarks.length > 0 || definition.limit_assumed) && (
            <ul className="flex flex-col gap-1 border-t px-3 py-2 text-meta text-muted-foreground">
              {definition.limit_assumed && <li>The assistant chose the limit. Tell it yours if it is different.</li>}
              {remarks.map((remark) => (
                <li key={remark}>{remark}</li>
              ))}
            </ul>
          )}
        </>
      )}
    </WidgetCard>
  )
}

type Texts = Map<string, { text: string; color: string }>
type Listed = { view: GroupsView; definition: AssistantGroupsDefinition; answer: GroupFigures; rows: Row[]; texts?: Texts }

/** Which groups are open to their devices. */
function useOpened() {
  const [opened, setOpened] = useState<string[]>([])
  return [opened, (key: string) => setOpened((before) => (before.includes(key) ? before.filter((one) => one !== key) : [...before, key]))] as const
}

/** The name of a row: a group opens to its devices, and a device to its page. */
function Name({ row, open, onToggle }: { row: Row; open?: boolean; onToggle?: () => void }) {
  const { org, visit } = useAssistant()
  const words = (
    <span className="min-w-0 wrap-anywhere">
      {row.name}
      {row.path && <span className="block text-meta text-muted-foreground">{row.path}</span>}
    </span>
  )
  if (row.device)
    return (
      <Button variant="link" className="h-auto min-w-0 justify-start p-0 text-left whitespace-normal text-foreground" onClick={() => visit(devicePath(org, row.device!))}>
        {words}
      </Button>
    )
  if (!row.opens || !onToggle) return words
  return (
    <button
      type="button"
      aria-expanded={open}
      className="tap-target -ml-1 flex min-w-0 items-start gap-1 rounded-sm text-left outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50"
      onClick={onToggle}
    >
      {open ? <ChevronDownIcon aria-hidden className="mt-0.5 size-4 shrink-0" /> : <ChevronRightIcon aria-hidden className="mt-0.5 size-4 shrink-0" />}
      {words}
    </button>
  )
}

/** Each group with its figure and its bar, or with its colour and percentage beside a doughnut. */
function Bars({ view, definition, answer, rows, texts }: Listed) {
  const [opened, toggle] = useOpened()
  const scale = scaleOf(rows)
  const line = (row: Row, of: GroupFigures, scale: ReturnType<typeof scaleOf>, open?: boolean) => {
    const change = changeText(row.figure, of.unit)
    const shown = texts?.get(row.key)
    return (
      <>
        <div className="flex items-start justify-between gap-3">
          <span className="flex min-w-0 items-start gap-2">
            {texts && !row.device && <ColorMark color={shown?.color} className={cn("mt-1 shrink-0", !shown && "bg-transparent")} />}
            <Name row={row} open={open} onToggle={() => toggle(row.key)} />
          </span>
          <span className="shrink-0 text-right tabular-nums">
            {shown && <span className="font-semibold">{shown.text} · </span>}
            {valueText(row.figure, of.unit)}
            {change && <span className="block text-meta text-muted-foreground">{change}</span>}
          </span>
        </div>
        {!texts && <Bar value={sizeOf(row.figure)} compared={row.figure.compared ?? null} {...scale} />}
      </>
    )
  }
  return (
    <>
      <ul className="flex flex-col gap-2" aria-label={view.title}>
        {rows.map((row) => {
          const open = opened.includes(row.key)
          return (
            <li key={row.key}>
              {line(row, answer, scale, open)}
              {open && row.opens && (
                <Behind view={view} definition={definition} group={row.opens} name={row.name}>
                  {(inside, devices) => (
                    <ul aria-label={`Devices of ${row.name}`} className="mt-1 flex flex-col gap-2 rounded-md bg-sunken px-3 py-2">
                      {devices.map((device) => (
                        <li key={device.key}>{line(device, inside, scaleOf(devices))}</li>
                      ))}
                    </ul>
                  )}
                </Behind>
              )}
            </li>
          )
        })}
      </ul>
      {answer.together && (
        <p className="mt-2 flex justify-between gap-3 border-t pt-2 font-semibold">
          <span>Together</span>
          <span className="text-right tabular-nums">
            {valueText(answer.together, answer.unit)}
            {changeText(answer.together, answer.unit) && <span className="block text-meta font-normal text-muted-foreground">{changeText(answer.together, answer.unit)}</span>}
          </span>
        </p>
      )}
    </>
  )
}

/** The devices of an opened group, read when it opens. */
function Behind({ view, definition, group, name, children }: { view: GroupsView; definition: AssistantGroupsDefinition; group: OpenedGroup; name: string; children: (answer: GroupFigures, rows: Row[]) => ReactNode }) {
  const answer = useGroups(view, definition, group)
  const rows = useMemo(() => (answer.data ? groupRows(answer.data) : []), [answer.data])
  if (answer.error)
    return (
      <div className="py-2">
        <RequestError error={answer.error}>
          <Button size="sm" variant="outline" onClick={() => void answer.refetch()}>
            Try again
          </Button>
        </RequestError>
      </div>
    )
  if (!answer.data) return <Skeleton aria-label={`Reading the devices of ${name}`} className="my-2 h-16" />
  return <>{children(answer.data, rows)}</>
}

function Figures({ view, definition, answer, rows, texts }: Listed) {
  const [opened, toggle] = useOpened()
  const now = answer.figure === "devices_now"
  const has = {
    share: Boolean(texts),
    before: rows.some(({ figure }) => figure.compared !== undefined),
    covered: rows.some(({ figure }) => figure.covered_percent !== undefined),
  }
  const columns = 2 + (now ? 3 : 0) + Number(has.share) + (has.before ? 2 : 0) + Number(has.covered)
  const end = "text-right tabular-nums"
  const cells = (row: Row, of: GroupFigures) => {
    const { figure } = row
    return (
      <>
        <TableCell className={end}>{figure.devices}</TableCell>
        <TableCell className={end}>{now ? figure.offline : valueText(figure, of.unit)}</TableCell>
        {now && [figure.online, figure.unknown, figure.never_seen].map((count, i) => <TableCell key={i} className={end}>{count}</TableCell>)}
        {has.share && <TableCell className={end}>{texts?.get(row.key)?.text ?? (row.key === "together" ? "100%" : "–")}</TableCell>}
        {has.before && (
          <>
            <TableCell className={end}>{valueText({ devices: 0, value: figure.compared, value_text: figure.compared_text }, of.unit)}</TableCell>
            <TableCell className={end}>{changeText(figure, of.unit) ?? "–"}</TableCell>
          </>
        )}
        {has.covered && <TableCell className={end}>{figure.covered_percent === undefined ? "–" : `${figure.covered_percent}%`}</TableCell>}
      </>
    )
  }
  const heads = ["Devices", now ? "Offline" : "Figure", ...(now ? ["Online", "Unknown", "Never seen"] : []), ...(has.share ? ["Share"] : []), ...(has.before ? ["Before", "Change"] : []), ...(has.covered ? ["Period with readings"] : [])]
  return (
    <Table>
      <caption className="sr-only">{view.title}: the figures of each group</caption>
      <TableHeader>
        <TableRow className="hover:bg-transparent">
          <TableHead scope="col">
            <span className="sr-only">Group</span>
          </TableHead>
          {heads.map((head) => (
            <TableHead key={head} scope="col" className="text-right">
              {head}
            </TableHead>
          ))}
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row) => {
          const open = opened.includes(row.key)
          return [
            <TableRow key={row.key} className="hover:bg-transparent">
              <th scope="row" className="min-w-32 px-2 py-1 text-left font-normal">
                <Name row={row} open={open} onToggle={() => toggle(row.key)} />
              </th>
              {cells(row, answer)}
            </TableRow>,
            open && row.opens && (
              <TableRow key={`${row.key} devices`} className="bg-sunken hover:bg-sunken">
                <TableCell colSpan={columns + 1} className="whitespace-normal">
                  <Behind view={view} definition={definition} group={row.opens} name={row.name}>
                    {(inside, devices) => (
                      <ul aria-label={`Devices of ${row.name}`} className="flex flex-col gap-1 pl-4">
                        {devices.map((device) => (
                          <li key={device.key} className="flex justify-between gap-3">
                            <Name row={device} />
                            <span className="shrink-0 text-right tabular-nums">
                              {valueText(device.figure, inside.unit)}
                              {changeText(device.figure, inside.unit) && <span className="block text-meta text-muted-foreground">{changeText(device.figure, inside.unit)}</span>}
                            </span>
                          </li>
                        ))}
                      </ul>
                    )}
                  </Behind>
                </TableCell>
              </TableRow>
            ),
          ]
        })}
        {answer.together && (
          <TableRow className="border-t-2 border-foreground/60 font-semibold hover:bg-transparent">
            <th scope="row" className="px-2 py-1 text-left">
              Together
            </th>
            {cells({ key: "together", name: "Together", apart: true, figure: answer.together }, answer)}
          </TableRow>
        )}
      </TableBody>
    </Table>
  )
}
