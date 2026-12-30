import { useEffect, useMemo, useRef, useState, type RefObject } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { useNavigate, useSearchParams } from "react-router-dom"
import { toast } from "sonner"
import type { Report, ReportComponent, ReportOpenEdition, ReportPage, ReportPeriodUnit } from "@iot-os/api-client"
import { Badge } from "@iot-os/ui/components/badge"
import { Button } from "@iot-os/ui/components/button"
import { DraftBar } from "@iot-os/ui/components/draft-bar"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@iot-os/ui/components/dropdown-menu"
import { SelectField, SwitchField, TextField } from "@iot-os/ui/components/form-fields"
import { InlineName } from "@iot-os/ui/components/inline-name"
import { Panel } from "@iot-os/ui/components/panel"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@iot-os/ui/components/tabs"
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile"
import { cn } from "@iot-os/ui/lib/utils"
import { WorkspacePage } from "@iot-os/ui/templates/workspace-page"
import { ArrowDownIcon, ArrowUpIcon, CpuIcon, EllipsisIcon, EyeIcon, HistoryIcon, Loader2Icon, PlayIcon, PlusIcon, RefreshCwIcon, Trash2Icon } from "lucide-react"
import { Confirm, RequestError, errorMessage } from "../components/forms"
import { usePageContext } from "../assistant/pageContext"
import { TimezoneField } from "../devices/TimezoneField"
import { api } from "../lib/api"
import { DevicesPanel } from "./DevicesPanel"
import { FigureDetails, type FigureDetail } from "./FigureDetails"
import { IssueDialog } from "./IssueDialog"
import { PageSettings } from "./PageSettings"
import { PdfPreview } from "./PdfPreview"
import { PresentView } from "./PresentView"
import { HiddenFigures, editionName } from "./ReportReader"
import { VersionsDialog } from "./VersionsDialog"
import { useFacts } from "./facts"
import { COMPONENTS, LIMITS, fitted, moved, newPage, periodLabel, periodOf, periodsUntil, reportsPath, today, unconfirmed } from "./model"
import { FittedPage, ReportPageView } from "./pages/ReportPageView"
import { editionKey, isCalculating, reportKey, useEdition, useEditionLogo } from "./requests"
import { UNSAVED, refusals, useDraft } from "./useDraft"

type Addable = Exclude<ReportComponent["component"], "about">
const ADDABLE: Addable[] = ["figures", "comparison", "trend", "times", "alerts", "text", "actions"]

/** What a page waits for, as its row says it. */
const WAITS: Record<string, string> = { open_question: "Has a question", unconfirmed_number: "To confirm", actions_not_confirmed: "To confirm" }

/** Remounted with the report as it is now when someone else changed it, or after going back to a version. */
export function ReportEditor({ org, report, draft }: { org: string; report: Report; draft: ReportOpenEdition }) {
  const [opened, setOpened] = useState({ report, draft, count: 0 })
  // The page that is open stays open when the report is loaded again.
  const shown = useRef<string | undefined>(undefined)
  const cache = useQueryClient()
  return (
    <Editor
      key={opened.count}
      org={org}
      report={opened.report}
      latest={report.revision}
      shown={shown}
      draft={opened.draft}
      onRestored={(next, edition) => setOpened(({ count }) => ({ report: next, draft: edition, count: count + 1 }))}
      onReload={async () => {
        const [next, edition] = await Promise.all([api.report(org, report.uuid), api.reportEdition(org, report.uuid, draft.uuid)])
        cache.setQueryData(reportKey(org, report.uuid), next)
        cache.setQueryData(editionKey(org, report.uuid, draft.uuid), edition)
        if (edition.state === "draft") setOpened(({ count }) => ({ report: next, draft: edition, count: count + 1 }))
      }}
    />
  )
}

function Editor({ org, report, latest, shown: kept, draft, onReload, onRestored }: { org: string; report: Report; /** The newest revision known here. */ latest: number; shown: RefObject<string | undefined>; draft: ReportOpenEdition; onReload: () => Promise<void>; onRestored: (report: Report, draft: ReportOpenEdition) => void }) {
  const navigate = useNavigate()
  const cache = useQueryClient()
  const phone = useIsMobile()
  const editor = useDraft(org, report, draft)
  const { form, setForm, error, conflict } = editor
  const { definition, texts } = form
  usePageContext({ item: { kind: "report", uuid: report.uuid, name: definition.title || "Report" } })
  // Saved beside this page, as by the assistant: nothing typed here waits, so the page follows.
  const behind = latest > editor.revision() && !editor.dirty && !editor.busy
  useEffect(() => {
    if (behind) void onReload().catch(() => null)
  }, [behind, latest])
  const query = useEdition(org, report.uuid, draft.uuid)
  const edition = query.data ?? draft
  const content = edition.content
  const calculating = isCalculating(edition)
  const facts = useFacts(org, definition)
  const logo = useEditionLogo(org, report.uuid, draft.uuid, content?.logo)
  // An agent's link opens the PDF at once.
  const [asked, setAsked] = useSearchParams()
  const [selected, setSelected] = useState(kept.current ?? definition.pages[0]?.id)
  kept.current = selected
  const [open, setOpen] = useState<"devices" | "issue" | "present" | "preview" | "versions" | "delete" | null>(() => (asked.has("pdf") ? "preview" : null))
  const [detail, setDetail] = useState<FigureDetail | null>(null)
  const [tab, setTab] = useState("page")
  const at = Math.max(0, definition.pages.findIndex((page) => page.id === selected))
  const page = definition.pages[at]
  const errors = useMemo(() => refusals(error), [error])
  const period = { starts_on: form.starts_on, ends_on: form.ends_on }
  const zone = definition.timezone ?? edition.timezone

  const setDefinition = (next: typeof definition) => setForm((before) => ({ ...before, definition: next }))
  const setPage = (next: ReportPage) => setDefinition({ ...definition, pages: definition.pages.map((one) => (one.id === next.id ? next : one)) })
  const refresh = useMutation({
    mutationFn: () => api.calculateReportEdition(org, report.uuid, draft.uuid),
    onSuccess: (answer) => answer.draft && cache.setQueryData(editionKey(org, report.uuid, draft.uuid), answer.draft),
    onError: (reason) => toast.error(errorMessage(reason)),
  })
  const openSaved = async (what: "present" | "preview" | "versions") => {
    if (await editor.settle()) setOpen(what)
    else toast.error(UNSAVED)
  }
  const waits = (id: string) => [...edition.blocks, ...edition.warnings].find((one) => one.page_id === id && one.code in WAITS)?.code
  const toConfirm = unconfirmed(definition)

  const closePreview = () => {
    setOpen(null)
    if (asked.has("pdf")) setAsked({}, { replace: true })
  }

  const add = (component: Addable) => {
    const made = newPage(component, definition, facts.of)
    if (!made) return
    // After the page that is open, and before the last one.
    const place = Math.min(at + 1, definition.pages.length - 1)
    setDefinition({ ...definition, pages: [...definition.pages.slice(0, place), made, ...definition.pages.slice(place)] })
    setSelected(made.id)
    setTab("page")
  }
  const remove = () => {
    const [gone, said] = [page, texts[page.id]]
    setDefinition({ ...definition, pages: definition.pages.filter((one) => one.id !== gone.id) })
    setSelected((definition.pages[at + 1] ?? definition.pages[at - 1]).id)
    toast.success(`Removed page ${at + 1}`, {
      action: {
        label: "Undo",
        onClick: () => {
          setForm((before) => {
            const pages = [...before.definition.pages]
            pages.splice(Math.min(at, pages.length - 1), 0, gone)
            return { ...before, definition: fitted({ ...before.definition, pages }), texts: said ? { ...before.texts, [gone.id]: said } : before.texts }
          })
          setSelected(gone.id)
        },
      },
    })
  }
  const move = (to: number) => setDefinition({ ...definition, pages: moved(definition.pages, at, to) })
  const last = definition.pages.length - 1
  const isAbout = page?.component === "about"
  const pageError = (id: string, i: number) => Object.keys(errors).some((field) => field.startsWith(`pages.${i}.`) || field.startsWith(`texts.${id}.`))

  // A page that went with its devices leaves the first one open.
  useEffect(() => {
    if (!definition.pages.some((one) => one.id === selected)) setSelected(definition.pages[0]?.id)
  }, [definition.pages, selected])

  const status = conflict ? "Not saved" : editor.busy ? "Saving…" : editor.dirty ? (error ? "Not saved" : "Saving…") : "Saved"
  const shown = content?.pages.find((one) => one.id === page?.id)
  const elsewhere = Object.entries(errors).filter(([field]) => !field.startsWith(`pages.${at}.`) && !field.startsWith(`texts.${page?.id}.`))
  const units = (unit: ReportPeriodUnit) => {
    const next = periodOf(unit, form.starts_on)
    const begun = next.starts_on <= today(zone) ? next : periodsUntil(unit, today(zone), 1)[0]
    setForm({
      ...form,
      ...begun,
      // A month has no hours to read, and a week has no weeks.
      definition: { ...definition, period: { ...definition.period, unit }, pages: definition.pages.map((one) => (one.component === "trend" ? { ...one, bucket: "1d" } : one)) },
    })
  }

  return (
    <>
      <WorkspacePage
        title={definition.title || "Report"}
        name={
          <InlineName
            label="Title of the report"
            value={definition.title}
            maxLength={LIMITS.title}
            aria-invalid={Boolean(errors.title) || undefined}
            onChange={(event) => setDefinition({ ...definition, title: event.target.value })}
          />
        }
        back={{ to: reportsPath(org), label: "Reports" }}
        helpContext="reports"
        actions={
          <>
            <Button variant="outline" disabled={!content} onClick={() => void openSaved("preview")}>
              <EyeIcon data-icon="inline-start" />
              Preview PDF
            </Button>
            <Button variant="outline" disabled={!content} onClick={() => void openSaved("present")}>
              <PlayIcon data-icon="inline-start" />
              Present
            </Button>
            <Button disabled={!content} onClick={() => setOpen("issue")}>
              Issue…
            </Button>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="ghost" size="icon-sm" aria-label="More for this report">
                  <EllipsisIcon />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuItem disabled={calculating || refresh.isPending} onSelect={() => refresh.mutate()}>
                  <RefreshCwIcon />
                  Read the figures again
                </DropdownMenuItem>
                <DropdownMenuItem onSelect={() => void openSaved("versions")}>
                  <HistoryIcon />
                  Versions…
                </DropdownMenuItem>
                {report.editions
                  .filter((one) => one.uuid !== draft.uuid)
                  .slice(0, 5)
                  .map((one) => (
                    <DropdownMenuItem key={one.uuid} onSelect={() => navigate(reportsPath(org, report.uuid, one.uuid))}>
                      Open {editionName(one)}
                    </DropdownMenuItem>
                  ))}
                {report.abilities.delete && (
                  <DropdownMenuItem variant="destructive" onSelect={() => setOpen("delete")}>
                    <Trash2Icon />
                    Delete report…
                  </DropdownMenuItem>
                )}
              </DropdownMenuContent>
            </DropdownMenu>
          </>
        }
        tools={
          <Button variant="outline" size="sm" onClick={() => setOpen("devices")}>
            <CpuIcon data-icon="inline-start" />
            Devices and targets
            {toConfirm > 0 && <Badge variant="warning">{toConfirm} to confirm</Badge>}
          </Button>
        }
        draft={
          <DraftBar tone={status === "Not saved" ? "critical" : "warning"} status={`Draft of ${periodLabel(period)}`} revision={<span role="status">{status}</span>}>
            {(calculating || refresh.isPending) && (
              <span className="inline-flex items-center gap-1.5">
                <Loader2Icon className="size-3.5 animate-spin" aria-hidden />
                Reading the figures{edition.calculation ? `, ${edition.calculation.done} of ${edition.calculation.of}` : ""}
              </span>
            )}
          </DraftBar>
        }
        notices={
          conflict ? (
            <Notice title="Someone else changed this report" text="Your changes since then are not saved. Copy what you want to keep, then load the report as it is now.">
              <Button variant="outline" size="sm" onClick={() => void onReload().catch((reason) => toast.error(errorMessage(reason)))}>
                Load the report as it is now
              </Button>
            </Notice>
          ) : elsewhere.length ? (
            <Notice title="Your last changes are not saved yet" text={[...new Set(elsewhere.map(([field, message]) => `${placeOf(field, definition.pages.map((one) => one.id))}${message}`))].join(" ")} />
          ) : error && Object.keys(errors).length === 0 ? (
            <RequestError error={error}>
              <Button variant="outline" size="sm" className="mt-2" disabled={editor.busy} onClick={() => void editor.save()}>
                Save again
              </Button>
            </RequestError>
          ) : edition.calculation?.status === "failed" ? (
            <Notice title="The figures could not be read" text={edition.blocks.find((block) => block.code === "figure_problem")?.message ?? "Read them again."}>
              <Button variant="outline" size="sm" disabled={refresh.isPending} onClick={() => refresh.mutate()}>
                Read the figures again
              </Button>
            </Notice>
          ) : null
        }
      >
        {/* As many columns as there is room for: the assistant can stand beside the page. */}
        <div className="@container min-w-0">
        <div className="grid min-w-0 items-start gap-4 @3xl:grid-cols-[13rem_minmax(0,1fr)] @5xl:grid-cols-[13rem_minmax(0,1fr)_21rem]">
          <Panel className="@max-3xl:hidden @3xl:@max-5xl:row-span-2 @3xl:sticky @3xl:top-3 @3xl:max-h-[calc(100dvh-1.5rem)] @3xl:overflow-y-auto">
            <nav aria-label="Pages">
              <ol className="flex flex-col p-1.5">
                {definition.pages.map((one, i) => (
                  <li key={one.id}>
                    <button
                      type="button"
                      aria-current={i === at ? "page" : undefined}
                      onClick={() => {
                        setSelected(one.id)
                        setTab("page")
                      }}
                      className={cn(
                        "flex w-full gap-2 rounded-box px-2 py-2 text-left text-body outline-none hover:bg-muted focus-visible:ring-3 focus-visible:ring-ring/50",
                        i === at && "bg-accent text-accent-foreground hover:bg-accent",
                      )}
                    >
                      <span className="w-4 shrink-0 text-right text-meta text-muted-foreground tabular-nums">{i + 1}</span>
                      <span className="min-w-0">
                        <span className="block text-meta text-muted-foreground">{COMPONENTS[one.component].name}</span>
                        <span className="line-clamp-2 wrap-anywhere">{texts[one.id]?.message?.text ?? content?.pages.find((each) => each.id === one.id)?.message?.text ?? "No message yet"}</span>
                        {pageError(one.id, i) ? <span className="block text-meta text-destructive">Needs a change</span> : waits(one.id) && <span className="block text-meta text-warning">{WAITS[waits(one.id)!]}</span>}
                      </span>
                    </button>
                  </li>
                ))}
              </ol>
            </nav>
            <div className="border-t p-2">
              <AddPage full add={add} may={(component) => newPageFits(component, definition, facts.of)} count={definition.pages.length} />
            </div>
          </Panel>

          {/* The page stays in view while its settings scroll. */}
          <div className="flex min-w-0 flex-col gap-3 @5xl:sticky @5xl:top-3">
            <div className="flex flex-wrap items-center gap-2">
              <div className="min-w-0 flex-1 basis-56 @3xl:hidden">
                <SelectField label="Page" labelHidden value={page?.id ?? ""} options={definition.pages.map((one, i) => ({ value: one.id, label: `${i + 1}. ${COMPONENTS[one.component].name}` }))} onChange={setSelected} />
              </div>
              <span className="text-body text-muted-foreground @max-3xl:hidden">
                Page {at + 1} of {definition.pages.length}
              </span>
              <div className="ml-auto flex items-center gap-1">
                <Button variant="ghost" size="icon-sm" aria-label="Move this page up" disabled={isAbout || at === 0} onClick={() => move(at - 1)}>
                  <ArrowUpIcon />
                </Button>
                <Button variant="ghost" size="icon-sm" aria-label="Move this page down" disabled={isAbout || at >= last - 1} onClick={() => move(at + 1)}>
                  <ArrowDownIcon />
                </Button>
                <Button variant="ghost" size="icon-sm" aria-label="Remove this page" disabled={isAbout} onClick={remove}>
                  <Trash2Icon />
                </Button>
                <span className="@3xl:hidden">
                  <AddPage add={add} may={(component) => newPageFits(component, definition, facts.of)} count={definition.pages.length} />
                </span>
              </div>
            </div>
            {edition.figures_hidden ? (
              <HiddenFigures />
            ) : (
              <Panel>
                {content && shown && shown.component === page?.component ? (
                  <FittedPage stacked={phone}>
                    <ReportPageView content={content} page={shown} number={content.pages.indexOf(shown) + 1} total={content.pages.length} draft version={edition.version} logo={logo} stacked={phone} onOpen={setDetail} />
                  </FittedPage>
                ) : (
                  <Skeleton className="aspect-video w-full rounded-none" aria-label="Making the page" />
                )}
              </Panel>
            )}
          </div>

          <Panel className="@3xl:@max-5xl:col-start-2">
            <Tabs value={tab} onValueChange={setTab} className="gap-0">
              <TabsList className="m-3 self-start">
                <TabsTrigger value="page">Page</TabsTrigger>
                <TabsTrigger value="report">Report</TabsTrigger>
              </TabsList>
              <TabsContent value="page" className="p-4 pt-1">
                {page && (
                  <PageSettings
                    key={page.id}
                    org={org}
                    page={page}
                    definition={definition}
                    facts={facts}
                    texts={texts[page.id]}
                    saved={edition.texts[page.id]}
                    onNumber={(text) => editor.apply(() => api.confirmReportNumber(org, report.uuid, draft.uuid, { page_id: page.id, text }))}
                    content={content}
                    period={period}
                    onPage={setPage}
                    onTexts={(next) => setForm((before) => ({ ...before, texts: { ...before.texts, [page.id]: next } }))}
                    error={(field) => errors[`pages.${at}.${field}`] ?? errors[`texts.${page.id}.${field}`] ?? errors[`texts.${page.id}.${field}.text`]}
                  />
                )}
              </TabsContent>
              <TabsContent value="report" className="flex flex-col gap-4 p-4 pt-1">
                <TextField label="Subtitle" optional maxLength={LIMITS.subtitle} value={definition.subtitle ?? ""} error={errors.subtitle} onChange={(event) => setDefinition({ ...definition, subtitle: event.target.value || null })} />
                <SelectField
                  label="Each edition covers"
                  value={definition.period.unit}
                  options={[
                    { value: "month", label: "A month" },
                    { value: "week", label: "A week, Monday to Sunday" },
                  ]}
                  onChange={(unit) => units(unit as ReportPeriodUnit)}
                />
                <SelectField
                  label="Period of this draft"
                  value={form.starts_on}
                  options={periodsWith(definition.period.unit, today(zone), period).map((one) => ({ value: one.starts_on, label: periodLabel(one) }))}
                  error={errors.starts_on}
                  onChange={(starts_on) => setForm({ ...form, ...periodOf(definition.period.unit, starts_on) })}
                />
                <SwitchField
                  label="Compare with the period before"
                  checked={definition.period.comparison === "previous"}
                  onCheckedChange={(compare) =>
                    setDefinition({
                      ...definition,
                      period: { ...definition.period, comparison: compare ? "previous" : "none" },
                      pages: compare ? definition.pages : definition.pages.map((one) => (one.component === "trend" ? { ...one, compared: false } : one)),
                    })
                  }
                  align="end"
                />
                <TimezoneField
                  label="Time zone"
                  help="Days begin at midnight here."
                  value={definition.timezone ?? ""}
                  allowNone
                  noneLabel={`From its devices${definition.timezone ? "" : ` (${edition.timezone})`}`}
                  onChange={(timezone) => setDefinition({ ...definition, timezone: timezone || null })}
                />
              </TabsContent>
            </Tabs>
          </Panel>
        </div>
        </div>
      </WorkspacePage>

      {open === "devices" && <DevicesPanel org={org} definition={definition} facts={facts} onChange={setDefinition} error={(field) => errors[field]} onClose={() => setOpen(null)} />}
      {open === "issue" && (
        <IssueDialog
          org={org}
          report={report.uuid}
          edition={draft.uuid}
          prepare={editor.settle}
          onRefresh={() => refresh.mutateAsync()}
          onPage={(id) => {
            setSelected(id)
            setTab("page")
            setOpen(null)
          }}
          onIssued={(issued) => {
            toast.success(`Issued ${periodLabel(period)}`)
            navigate(reportsPath(org, report.uuid, issued?.uuid ?? draft.uuid))
          }}
          onClose={() => setOpen(null)}
        />
      )}
      {open === "present" && content && <PresentView content={content} start={Math.max(0, content.pages.findIndex((one) => one.id === page?.id))} draft version={edition.version} issuedOn={null} logo={logo} onClose={() => setOpen(null)} />}
      {open === "preview" && <PdfPreview org={org} report={report.uuid} edition={draft.uuid} title={`${definition.title}, ${periodLabel(period)}, draft`} onClose={closePreview} />}
      {open === "versions" && (
        <VersionsDialog
          org={org}
          report={report.uuid}
          revision={editor.revision()}
          onRestore={async (version) => {
            const answer = await editor.apply((revision) => api.restoreReport(org, report.uuid, version, revision))
            toast.success("Went back to the version you chose")
            if (answer.draft) onRestored(answer.report, answer.draft)
            else await onReload()
          }}
          onClose={() => setOpen(null)}
        />
      )}
      {content && <FigureDetails content={content} detail={detail} onClose={() => setDetail(null)} />}
      <Confirm
        open={open === "delete"}
        title={`Delete ${definition.title || "this report"}?`}
        description="It is deleted with all its editions, issued ones and their PDFs too. This cannot be undone."
        action="Delete report"
        onClose={() => setOpen(null)}
        onConfirm={async () => {
          await api.deleteReport(org, report.uuid)
          editor.discard()
          toast.success(`Deleted ${definition.title}`)
          void cache.invalidateQueries({ queryKey: ["reports", org] })
          navigate(reportsPath(org))
        }}
      />
    </>
  )
}

/** The latest periods, with the draft's own where it is older. */
function periodsWith(unit: ReportPeriodUnit, day: string, own: { starts_on: string; ends_on: string }) {
  const periods = periodsUntil(unit, day, unit === "month" ? 24 : 26)
  return periods.some((one) => one.starts_on === own.starts_on) ? periods : [...periods, own]
}

const newPageFits = (component: Addable, definition: Parameters<typeof newPage>[1], factsOf: Parameters<typeof newPage>[2]) => newPage(component, definition, factsOf) !== null

/** Where a refused field is, for a message away from the field. */
function placeOf(field: string, pages: string[]) {
  const page = /^pages\.(\d+)\./.exec(field)
  if (page) return `Page ${Number(page[1]) + 1}: `
  const text = /^texts\.([^.]+)\./.exec(field)
  if (text) return `Page ${pages.indexOf(text[1]) + 1}: `
  return /^(measures|groups|targets)/.test(field) ? "Devices and targets: " : ""
}

function Notice({ title, text, children }: { title: string; text: string; children?: React.ReactNode }) {
  return (
    <div role="alert" className="flex flex-wrap items-center gap-3 rounded-box border border-destructive/40 bg-destructive/5 px-4 py-3 text-body">
      <div className="min-w-0 flex-1 basis-72">
        <p className="font-semibold">{title}</p>
        <p className="wrap-anywhere">{text}</p>
      </div>
      {children}
    </div>
  )
}

function AddPage({ add, may, count, full = false }: { add: (component: Addable) => void; may: (component: Addable) => boolean; count: number; full?: boolean }) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="outline" size="sm" className={cn(full && "w-full")} disabled={count >= LIMITS.pages} title={count >= LIMITS.pages ? `A report has at most ${LIMITS.pages} pages.` : undefined}>
          <PlusIcon data-icon="inline-start" />
          Add a component
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-80 max-w-[calc(100vw-2rem)]">
        {ADDABLE.map((component) => {
          const fits = may(component)
          return (
            <DropdownMenuItem key={component} disabled={!fits} onSelect={() => add(component)} className="flex-col items-start gap-0">
              <span className="font-medium">{COMPONENTS[component].name}</span>
              <span className="text-meta text-muted-foreground">{fits ? COMPONENTS[component].about : component === "times" ? "Needs a state, or a measure with a limit." : "Needs a measure that fits it."}</span>
            </DropdownMenuItem>
          )
        })}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
