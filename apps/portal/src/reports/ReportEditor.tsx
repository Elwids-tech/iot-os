import { useEffect, useMemo, useRef, useState, type RefObject } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { useNavigate, useSearchParams } from "react-router-dom"
import { toast } from "sonner"
import type { EditableReport, ReportComparison, ReportComponent, ReportOpenEdition, ReportPage, ReportPageTexts, ReportPeriodUnit } from "@iot-os/api-client"
import { Badge } from "@iot-os/ui/components/badge"
import { Button } from "@iot-os/ui/components/button"
import { DraftBar } from "@iot-os/ui/components/draft-bar"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@iot-os/ui/components/dropdown-menu"
import { SelectField, TextField } from "@iot-os/ui/components/form-fields"
import { InlineName } from "@iot-os/ui/components/inline-name"
import { Panel } from "@iot-os/ui/components/panel"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@iot-os/ui/components/tabs"
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile"
import { cn } from "@iot-os/ui/lib/utils"
import { WorkspacePage } from "@iot-os/ui/templates/workspace-page"
import { ArrowDownIcon, ArrowUpIcon, CalendarClockIcon, CalendarPlusIcon, CpuIcon, EllipsisIcon, EyeIcon, HistoryIcon, Loader2Icon, MailIcon, PlayIcon, PlusIcon, RefreshCwIcon, Trash2Icon, UsersRoundIcon } from "lucide-react"
import { Confirm, RequestError, errorMessage } from "../components/forms"
import { usePageContext } from "../assistant/pageContext"
import { TimezoneField } from "../devices/TimezoneField"
import { api } from "../lib/api"
import { DevicesPanel } from "./DevicesPanel"
import { EditionField } from "./EditionField"
import { FigureDetails, type FigureDetail } from "./FigureDetails"
import { IssueDialog } from "./IssueDialog"
import { PageRail } from "./PageRail"
import { PageSettings } from "./PageSettings"
import { PageWords } from "./PageWords"
import { PrepareDialog } from "./NextEdition"
import { PdfPreview } from "./PdfPreview"
import { PeriodField } from "./PeriodFields"
import { PresentView } from "./PresentView"
import { HiddenFigures } from "./ReportReader"
import { RecipientsDialog } from "./RecipientsDialog"
import { ScheduleDialog, nextRunText } from "./ScheduleDialog"
import { ShareReport } from "./ShareReport"
import { VersionsDialog } from "./VersionsDialog"
import { useFacts } from "./facts"
import { COMPONENTS, LIMITS, PERIODS, comparisons, fitted, forPeriods, mayEdit, moved, newPage, periodLabel, periodOf, reportsPath, today, unconfirmed } from "./model"
import { PageGlyph } from "./pages/PageGlyph"
import { FittedPage, ReportPageView } from "./pages/ReportPageView"
import { editionKey, isCalculating, reportKey, useEdition, useEditionLogo, useReport } from "./requests"
import { UNSAVED, refusals, useDraft } from "./useDraft"

type Addable = Exclude<ReportComponent["component"], "about">
const ADDABLE: Addable[] = ["figures", "comparison", "trend", "times", "alerts", "text", "actions"]

/** What a page waits for, as its row says it. */
const WAITS: Record<string, string> = { open_question: "Has a question", unconfirmed_number: "To confirm", actions_not_confirmed: "To confirm" }

/** Remounted with the report as it is now when someone else changed it, or after going back to a version. */
export function ReportEditor({ org, report, draft }: { org: string; report: EditableReport; draft: ReportOpenEdition }) {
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
        if (mayEdit(next) && edition.state === "draft") setOpened(({ count }) => ({ report: next, draft: edition, count: count + 1 }))
      }}
    />
  )
}

function Editor({ org, report, latest, shown: kept, draft, onReload, onRestored }: { org: string; report: EditableReport; /** The newest revision known here. */ latest: number; shown: RefObject<string | undefined>; draft: ReportOpenEdition; onReload: () => Promise<void>; onRestored: (report: EditableReport, draft: ReportOpenEdition) => void }) {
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
  // The report as it was opened, but for its schedule: that is saved beside the draft.
  const schedule = (useReport(org, report.uuid).data ?? report).schedule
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
  const [open, setOpen] = useState<"devices" | "issue" | "present" | "preview" | "versions" | "prepare" | "share" | "recipients" | "schedule" | "delete" | null>(() => (asked.has("pdf") ? "preview" : null))
  const [detail, setDetail] = useState<FigureDetail | null>(null)
  const [tab, setTab] = useState("page")
  const at = Math.max(0, definition.pages.findIndex((page) => page.id === selected))
  const page = definition.pages[at]
  const errors = useMemo(() => refusals(error), [error])
  const period = { starts_on: form.starts_on, ends_on: form.ends_on }
  const zone = definition.timezone ?? edition.timezone
  const corrects = draft.version > 1

  const setDefinition = (next: typeof definition) => setForm((before) => ({ ...before, definition: next }))
  const setPage = (next: ReportPage) => setDefinition({ ...definition, pages: definition.pages.map((one) => (one.id === next.id ? next : one)) })
  const refresh = useMutation({
    mutationFn: () => api.calculateReportEdition(org, report.uuid, draft.uuid),
    onSuccess: (answer) => answer.draft && cache.setQueryData(editionKey(org, report.uuid, draft.uuid), answer.draft),
    onError: (reason) => toast.error(errorMessage(reason)),
  })
  const openSaved = async (what: "present" | "preview" | "versions" | "prepare" | "schedule") => {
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
  const move = (from: number, to: number) => {
    setSelected(definition.pages[from].id)
    setDefinition({ ...definition, pages: moved(definition.pages, from, to) })
  }
  const words = useRef<HTMLDivElement>(null)
  /** From the words on the page to where they are written. */
  const toWords = (which: "message" | "body") => words.current?.querySelector<HTMLTextAreaElement>(`[data-words=${which}] textarea`)?.focus()
  const onTexts = (next: ReportPageTexts) => setForm((before) => ({ ...before, texts: { ...before.texts, [page.id]: next } }))
  const errorOf = (field: string) => errors[`pages.${at}.${field}`] ?? errors[`texts.${page?.id}.${field}`] ?? errors[`texts.${page?.id}.${field}.text`]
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
    // Chosen dates start as the period it had.
    const next = unit === "dates" ? period : periodOf(unit, form.starts_on)
    setForm({ ...form, ...(next.starts_on <= today(zone) ? next : periodOf(unit, today(zone))), definition: forPeriods(definition, unit) })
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
                {report.abilities.share && (
                  <DropdownMenuItem onSelect={() => setOpen("share")}>
                    <UsersRoundIcon />
                    Share…
                  </DropdownMenuItem>
                )}
                {report.abilities.share && (
                  <DropdownMenuItem onSelect={() => setOpen("recipients")}>
                    <MailIcon />
                    Who gets it by email…
                  </DropdownMenuItem>
                )}
                {report.abilities.schedule && (
                  <DropdownMenuItem onSelect={() => void openSaved("schedule")}>
                    <CalendarClockIcon />
                    Schedule…
                  </DropdownMenuItem>
                )}
                <DropdownMenuItem disabled={calculating || refresh.isPending} onSelect={() => refresh.mutate()}>
                  <RefreshCwIcon />
                  Read the figures again
                </DropdownMenuItem>
                <DropdownMenuItem onSelect={() => void openSaved("versions")}>
                  <HistoryIcon />
                  Versions…
                </DropdownMenuItem>
                <DropdownMenuItem onSelect={() => void openSaved("prepare")}>
                  <CalendarPlusIcon />
                  Prepare another period…
                </DropdownMenuItem>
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
          <>
            {report.editions.length > 1 && (
              <div className="w-56">
                <EditionField value={draft} editions={report.editions} onChange={(uuid) => navigate(reportsPath(org, report.uuid, uuid))} />
              </div>
            )}
            <Button variant="outline" size="sm" onClick={() => setOpen("devices")}>
              <CpuIcon data-icon="inline-start" />
              Devices and targets
              {toConfirm > 0 && <Badge variant="warning">{toConfirm} to confirm</Badge>}
            </Button>
          </>
        }
        draft={
          <DraftBar tone={status === "Not saved" ? "critical" : "warning"} status={draft.version > 1 ? `Correction of ${periodLabel(period)}, version ${draft.version}` : `Draft of ${periodLabel(period)}`} revision={<span role="status">{status}</span>}>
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
          ) : edition.held ? (
            <Notice title="Not sent by itself" text={edition.held.message} quiet />
          ) : null
        }
      >
        {/*
         * As many columns as there is room for: the assistant can stand beside the page. With
         * three, the page stands on a stage with its words under it, and stays in view while the
         * settings scroll.
         */}
        <div className="@container flex min-w-0 flex-1 flex-col">
          <div className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)] gap-4 @max-3xl:content-start @3xl:grid-cols-[13rem_minmax(0,1fr)] @3xl:gap-0 @3xl:overflow-clip @3xl:rounded-panel @3xl:bg-card @3xl:shadow-panel @5xl:grid-cols-[13rem_minmax(0,1fr)_21rem]">
            <div className="border-r @max-3xl:hidden @3xl:@max-5xl:row-span-2">
              <div data-rail-scroll className="sticky top-3 flex max-h-[calc(100dvh-6.5rem)] flex-col overflow-y-auto">
                <PageRail
                  label="Pages"
                  current={at}
                  content={content}
                  logo={logo}
                  draft
                  pages={definition.pages.map((one, i) => ({
                    id: one.id,
                    component: one.component,
                    message: texts[one.id]?.message?.text ?? content?.pages.find((each) => each.id === one.id)?.message?.text,
                    note: pageError(one.id, i) ? <span className="block text-destructive">Needs a change</span> : waits(one.id) && <span className="block text-warning">{WAITS[waits(one.id)!]}</span>,
                  }))}
                  onOpen={(id) => {
                    setSelected(id)
                    setTab("page")
                  }}
                  onMove={move}
                />
                <div className="sticky bottom-0 mt-auto border-t bg-card p-2">
                  <AddPage full add={add} may={(component) => newPageFits(component, definition, facts.of)} count={definition.pages.length} />
                </div>
              </div>
            </div>

            <div className="min-w-0">
              <div className="flex min-w-0 flex-col @max-3xl:gap-4 @5xl:sticky @5xl:top-3 @5xl:h-full @5xl:max-h-[calc(100dvh-6.5rem)]">
                <div className="flex min-w-0 shrink-0 flex-col gap-3 @3xl:bg-sunken @3xl:p-4 @3xl:pt-2 @5xl:flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <div className="min-w-0 flex-1 basis-56 @3xl:hidden">
                      <SelectField label="Page" labelHidden value={page?.id ?? ""} options={definition.pages.map((one, i) => ({ value: one.id, label: `${i + 1}. ${COMPONENTS[one.component].name}` }))} onChange={setSelected} />
                    </div>
                    <p className="text-body text-muted-foreground @max-3xl:hidden">
                      <span className="font-medium text-foreground">{page && COMPONENTS[page.component].name}</span>, page {at + 1} of {definition.pages.length}
                    </p>
                    <div className="ml-auto flex items-center gap-1">
                      <Button variant="ghost" size="icon-sm" aria-label="Move this page up" disabled={isAbout || at === 0} onClick={() => move(at, at - 1)}>
                        <ArrowUpIcon />
                      </Button>
                      <Button variant="ghost" size="icon-sm" aria-label="Move this page down" disabled={isAbout || at >= last - 1} onClick={() => move(at, at + 1)}>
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
                    // As large as the stage is, with the whole page and its words in sight.
                    <Panel className="mx-auto w-full shadow-raised @5xl:my-auto @5xl:max-w-[max(32rem,calc((100dvh-22rem)*16/9))]">
                      {content && shown && shown.component === page?.component ? (
                        <FittedPage stacked={phone}>
                          <ReportPageView content={content} page={shown} number={content.pages.indexOf(shown) + 1} total={content.pages.length} draft version={edition.version} logo={logo} stacked={phone} onOpen={setDetail} onWords={phone || isAbout ? undefined : toWords} />
                        </FittedPage>
                      ) : (
                        <Skeleton className="aspect-video w-full rounded-none" aria-label="Making the page" />
                      )}
                    </Panel>
                  )}
                </div>
                {page && !isAbout && (
                  <div ref={words} className="@container min-w-0 rounded-panel bg-card p-4 shadow-panel @3xl:rounded-none @3xl:border-t @3xl:shadow-none @5xl:min-h-0 @5xl:overflow-y-auto">
                    <PageWords
                      key={page.id}
                      page={page}
                      texts={texts[page.id]}
                      saved={edition.texts[page.id]}
                      content={content}
                      before={edition.for_reference}
                      onTexts={onTexts}
                      onNumber={(text) => editor.apply(() => api.confirmReportNumber(org, report.uuid, draft.uuid, { page_id: page.id, text }))}
                      error={errorOf}
                    />
                  </div>
                )}
              </div>
            </div>

            <div className="min-w-0 rounded-panel bg-card shadow-panel @3xl:rounded-none @3xl:border-t @3xl:shadow-none @3xl:@max-5xl:col-start-2 @5xl:border-t-0 @5xl:border-l">
              <Tabs value={tab} onValueChange={setTab} className="gap-0">
                <TabsList className="m-3 self-start">
                  <TabsTrigger value="page">Page</TabsTrigger>
                  <TabsTrigger value="report">Report</TabsTrigger>
                </TabsList>
                <TabsContent value="page" className="p-4 pt-1">
                  {page && <PageSettings key={page.id} org={org} page={page} definition={definition} facts={facts} texts={texts[page.id]} content={content} period={period} before={edition.for_reference} onPage={setPage} onTexts={onTexts} error={errorOf} />}
                </TabsContent>
                <TabsContent value="report" className="flex flex-col gap-4 p-4 pt-1">
                  <TextField label="Subtitle" optional maxLength={LIMITS.subtitle} value={definition.subtitle ?? ""} error={errors.subtitle} onChange={(event) => setDefinition({ ...definition, subtitle: event.target.value || null })} />
                  <SelectField
                    label="Each edition covers"
                    value={definition.period.unit}
                    options={PERIODS}
                    disabled={corrects}
                    help={corrects ? "A correction keeps the period of the edition." : undefined}
                    onChange={(unit) => units(unit as ReportPeriodUnit)}
                  />
                  <PeriodField label="Period of this draft" unit={definition.period.unit} value={period} zone={zone} disabled={corrects} error={errors.starts_on ?? errors.ends_on} onChange={(next) => setForm({ ...form, ...next })} />
                  <SelectField
                    label="Compared with"
                    value={definition.period.comparison}
                    options={comparisons(definition.period.unit)}
                    error={errors["period.comparison"]}
                    onChange={(value) =>
                      setDefinition({
                        ...definition,
                        period: { ...definition.period, comparison: value as ReportComparison },
                        pages: value !== "none" ? definition.pages : definition.pages.map((one) => (one.component === "trend" ? { ...one, compared: false } : one)),
                      })
                    }
                  />
                  <TimezoneField
                    label="Time zone"
                    help="Days begin at midnight here."
                    value={definition.timezone ?? ""}
                    allowNone
                    noneLabel={`From its devices${definition.timezone ? "" : ` (${edition.timezone})`}`}
                    onChange={(timezone) => setDefinition({ ...definition, timezone: timezone || null })}
                  />
                  {report.abilities.schedule && (
                    <div className="flex items-center justify-between gap-3 text-body">
                      <div className="min-w-0">
                        <p className="font-medium">Next draft</p>
                        <p className="text-muted-foreground">{schedule ? nextRunText(schedule) : "Prepared by hand"}</p>
                      </div>
                      <Button variant="outline" size="sm" onClick={() => void openSaved("schedule")}>
                        Schedule…
                      </Button>
                    </div>
                  )}
                </TabsContent>
              </Tabs>
            </div>
          </div>
        </div>
      </WorkspacePage>

      {open === "devices" && <DevicesPanel org={org} definition={definition} period={period} facts={facts} onChange={setDefinition} error={(field) => errors[field]} onClose={() => setOpen(null)} />}
      {open === "prepare" && <PrepareDialog org={org} report={report} onClose={() => setOpen(null)} />}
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
      {open === "schedule" && <ScheduleDialog org={org} report={{ uuid: report.uuid, title: definition.title || report.title }} onClose={() => setOpen(null)} />}
      {open === "recipients" && <RecipientsDialog org={org} report={{ uuid: report.uuid, title: definition.title || report.title }} onClose={() => setOpen(null)} />}
      {open === "share" && <ShareReport org={org} report={report} onClose={() => setOpen(null)} />}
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

const newPageFits = (component: Addable, definition: Parameters<typeof newPage>[1], factsOf: Parameters<typeof newPage>[2]) => newPage(component, definition, factsOf) !== null

/** Where a refused field is, for a message away from the field. */
function placeOf(field: string, pages: string[]) {
  const page = /^pages\.(\d+)\./.exec(field)
  if (page) return `Page ${Number(page[1]) + 1}: `
  const text = /^texts\.([^.]+)\./.exec(field)
  if (text) return `Page ${pages.indexOf(text[1]) + 1}: `
  return /^(measures|groups|targets)/.test(field) ? "Devices and targets: " : ""
}

function Notice({ title, text, quiet = false, children }: { title: string; text: string; /** Says what is, and not that something went wrong. */ quiet?: boolean; children?: React.ReactNode }) {
  return (
    <div role={quiet ? "note" : "alert"} className={cn("flex flex-wrap items-center gap-3 rounded-box border px-4 py-3 text-body", quiet ? "border-warning/40 bg-warning/5" : "border-destructive/40 bg-destructive/5")}>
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
      <DropdownMenuContent align="start" className="w-96 max-w-[calc(100vw-2rem)]">
        {ADDABLE.map((component) => {
          const fits = may(component)
          return (
            <DropdownMenuItem key={component} disabled={!fits} onSelect={() => add(component)} className="items-start gap-3">
              {/* A menu makes its icons small; this is a picture. */}
              <PageGlyph component={component} className="size-auto w-16 shrink-0" />
              <span className="flex min-w-0 flex-col">
                <span className="font-medium">{COMPONENTS[component].name}</span>
                <span className="text-meta text-muted-foreground">{fits ? COMPONENTS[component].about : component === "times" ? "Needs a state, or a measure with a limit." : "Needs a measure that fits it."}</span>
              </span>
            </DropdownMenuItem>
          )
        })}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
