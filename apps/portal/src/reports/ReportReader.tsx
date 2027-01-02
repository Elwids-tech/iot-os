import { useEffect, useRef, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useNavigate, useSearchParams } from "react-router-dom"
import { toast } from "sonner"
import type { Report, ReportEdition } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@iot-os/ui/components/dropdown-menu"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { Panel } from "@iot-os/ui/components/panel"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile"
import { WorkspacePage } from "@iot-os/ui/templates/workspace-page"
import { CalendarClockIcon, CalendarPlusIcon, DownloadIcon, EllipsisIcon, FilePenLineIcon, FileTextIcon, MailIcon, MailXIcon, PlayIcon, PresentationIcon, Trash2Icon, UsersRoundIcon } from "lucide-react"
import { Confirm, LoadError, errorMessage } from "../components/forms"
import { usePageContext } from "../assistant/pageContext"
import { api } from "../lib/api"
import { downloadFile } from "../lib/download"
import { EditionField, editionName } from "./EditionField"
import { FigureDetails, type FigureDetail } from "./FigureDetails"
import { PrepareDialog, mayCorrect, useNewDraft } from "./NextEdition"
import { PageRail } from "./PageRail"
import { PresentView } from "./PresentView"
import { PdfPreview } from "./PdfPreview"
import { RecipientsDialog } from "./RecipientsDialog"
import { SendDialog } from "./SendDialog"
import { ScheduleDialog } from "./ScheduleDialog"
import { ShareReport } from "./ShareReport"
import { longDay, mayEdit, periodLabel, reportsPath, today } from "./model"
import { FittedPage, ReportPageView } from "./pages/ReportPageView"
import { useEdition, useEditionLogo } from "./requests"

const files = {
  pdf: (org: string, report: string, edition: string) => api.reportEditionPdf(org, report, edition),
  pptx: (org: string, report: string, edition: string) => api.reportEditionPresentation(org, report, edition),
}

/** An edition as a file, saved under the report's own name. */
export function useReportDownload(org: string, report: string, title: string, kind: keyof typeof files) {
  return useMutation({
    mutationFn: async (edition: ReportEdition) => {
      const file = await files[kind](org, report, edition.uuid)
      downloadFile(`${title}, ${editionName(edition)}.${kind}`.replace(/[\\/:*?"<>|]/g, " "), file, file.type)
    },
    onError: (error) => toast.error(errorMessage(error)),
  })
}

/** An edition to read (FR-032): its pages under each other, each figure opening to what stands behind it. */
export function ReportReader({ org, report, edition }: { org: string; report: Report; edition: ReportEdition }) {
  const navigate = useNavigate()
  const cache = useQueryClient()
  const phone = useIsMobile()
  const query = useEdition(org, report.uuid, edition.uuid)
  const open = query.data
  const logo = useEditionLogo(org, report.uuid, edition.uuid, open?.content?.logo)
  const [presenting, setPresenting] = useState(false)
  // An agent's link opens the PDF at once.
  const [asked, setAsked] = useSearchParams()
  const [previewing, setPreviewing] = useState(asked.has("pdf"))
  const [detail, setDetail] = useState<FigureDetail | null>(null)
  const [deleting, setDeleting] = useState(false)
  const download = useReportDownload(org, report.uuid, report.title, "pdf")
  const slides = useReportDownload(org, report.uuid, report.title, "pptx")
  const isDraft = edition.state === "draft"
  const [choosing, setChoosing] = useState(false)
  const [correcting, setCorrecting] = useState(false)
  const [sharing, setSharing] = useState(false)
  const [scheduling, setScheduling] = useState(false)
  const [sending, setSending] = useState(false)
  const [choosingPeople, setChoosingPeople] = useState(false)
  const emailsKey = ["report-emails", org, report.uuid]
  const emails = useQuery({ queryKey: emailsKey, queryFn: () => api.reportOwnEmails(org, report.uuid) }).data
  const stopEmails = useMutation({
    mutationFn: (stop: boolean) => api.stopReportEmails(org, report.uuid, stop),
    onSuccess: (now) => {
      cache.setQueryData(emailsKey, now)
      toast.success(now.stopped ? "You get no more emails of this report" : "You get this report by email again")
    },
    onError: (error) => toast.error(errorMessage(error)),
  })
  // The next period stands out once it is over and the one before is issued.
  const next = report.abilities.edit && report.next_period?.over && report.editions[0]?.state === "issued" ? report.next_period : null
  const prepare = useNewDraft(org, report.uuid, () => api.prepareReportEdition(org, report.uuid))
  const correct = useNewDraft(org, report.uuid, () => api.correctReportEdition(org, report.uuid, edition.uuid))
  const title = open?.content?.title ?? report.title
  const reading = useReading(open?.content?.pages.length ?? 0)
  const others = report.editions
  usePageContext({ item: { kind: "report", uuid: report.uuid, name: report.title } })
  // An organization keeps one edition: without it only the report itself can go.
  const mayDelete = report.abilities.delete && others.length > 1
  return (
    <>
      <WorkspacePage
        title={title}
        back={{ to: reportsPath(org), label: "Reports" }}
        helpContext="reports"
        actions={
          <>
            <Button variant="outline" disabled={!open?.content || download.isPending} onClick={() => download.mutate(edition)}>
              <DownloadIcon data-icon="inline-start" />
              {download.isPending ? "Downloading…" : "Download PDF"}
            </Button>
            <Button variant={next ? "outline" : "default"} disabled={!open?.content} onClick={() => setPresenting(true)}>
              <PlayIcon data-icon="inline-start" />
              Present
            </Button>
            {next && (
              <Button disabled={prepare.isPending} onClick={() => prepare.mutate(undefined, { onError: (error) => toast.error(errorMessage(error)) })}>
                <CalendarPlusIcon data-icon="inline-start" />
                {prepare.isPending ? "Preparing…" : `Prepare ${periodLabel(next)}`}
              </Button>
            )}
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="ghost" size="icon-sm" aria-label="More for this edition">
                  <EllipsisIcon />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-60">
                {report.abilities.edit && !isDraft && (
                  <DropdownMenuItem onSelect={() => setSending(true)}>
                    <MailIcon />
                    Send by email…
                  </DropdownMenuItem>
                )}
                {emails?.listed && (
                  <DropdownMenuItem disabled={stopEmails.isPending} onSelect={() => stopEmails.mutate(!emails.stopped)}>
                    {emails.stopped ? <MailIcon /> : <MailXIcon />}
                    {emails.stopped ? "Get its emails again" : "Stop emails"}
                  </DropdownMenuItem>
                )}
                {report.abilities.share && (
                  <DropdownMenuItem onSelect={() => setSharing(true)}>
                    <UsersRoundIcon />
                    Share…
                  </DropdownMenuItem>
                )}
                {report.abilities.schedule && (
                  <DropdownMenuItem onSelect={() => setScheduling(true)}>
                    <CalendarClockIcon />
                    Schedule…
                  </DropdownMenuItem>
                )}
                <DropdownMenuItem onSelect={() => setPreviewing(true)}>
                  <FileTextIcon />
                  Show the PDF
                </DropdownMenuItem>
                {!isDraft && (
                  <DropdownMenuItem disabled={!open?.content || slides.isPending} onSelect={() => slides.mutate(edition)}>
                    <PresentationIcon />
                    Download for PowerPoint
                  </DropdownMenuItem>
                )}
                {report.abilities.edit && (
                  <DropdownMenuItem onSelect={() => setChoosing(true)}>
                    <CalendarPlusIcon />
                    Prepare another period…
                  </DropdownMenuItem>
                )}
                {mayCorrect(report, edition) && (
                  <DropdownMenuItem onSelect={() => setCorrecting(true)}>
                    <FilePenLineIcon />
                    Correct this edition…
                  </DropdownMenuItem>
                )}
                {mayDelete && (
                  <DropdownMenuItem variant="destructive" onSelect={() => setDeleting(true)}>
                    <Trash2Icon />
                    Delete this edition…
                  </DropdownMenuItem>
                )}
              </DropdownMenuContent>
            </DropdownMenu>
          </>
        }
        tools={
          others.length > 1 ? (
            <div className="w-64">
              <EditionField value={edition} editions={others} onChange={(uuid) => navigate(reportsPath(org, report.uuid, uuid))} />
            </div>
          ) : (
            <span className="text-body text-muted-foreground">{editionName(edition)}</span>
          )
        }
        draft={
          isDraft ? (
            <StatusMark tone="warning">Draft, not issued</StatusMark>
          ) : (
            <span className="text-body text-muted-foreground">
              Issued on {longDay(today(edition.timezone, new Date(edition.issued_at ?? edition.updated_at)))}
              {edition.automatic ? " without review" : ""}
              {edition.issued_by && (edition.automatic ? `, on the schedule of ${edition.issued_by.name}` : ` by ${edition.issued_by.name}`)}
              {edition.replaced && ", replaced by a later version"}
            </span>
          )
        }
      >
        {query.error ? (
          <LoadError error={query.error} what="this edition" onRetry={query.refetch} busy={query.isFetching} />
        ) : !open ? (
          <Skeleton className="mx-auto aspect-video w-full max-w-5xl" aria-label="Opening the pages" />
        ) : open.content ? (
          <div className="@container min-w-0">
            <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] items-start gap-4 @4xl:grid-cols-[13rem_minmax(0,1fr)]">
              <Panel data-rail-scroll className="sticky top-3 max-h-[calc(100dvh-1.5rem)] overflow-y-auto @max-4xl:hidden">
                <PageRail label="Go to a page" current={reading.at} content={open.content} logo={logo} draft={isDraft} pages={open.content.pages.map((page) => ({ id: page.id, component: page.component, message: page.message?.text }))} onOpen={reading.goTo} />
              </Panel>
              <ol ref={reading.list} aria-label="Pages" className="mx-auto flex w-full max-w-5xl flex-col gap-5">
                {open.content.pages.map((page, i) => (
                  <li key={page.id} data-page={page.id} className="scroll-mt-3">
                    <Panel>
                      <FittedPage stacked={phone}>
                        <ReportPageView content={open.content!} page={page} number={i + 1} total={open.content!.pages.length} draft={isDraft} version={edition.version} issuedOn={edition.issued_at} logo={logo} stacked={phone} onOpen={setDetail} />
                      </FittedPage>
                    </Panel>
                  </li>
                ))}
              </ol>
            </div>
          </div>
        ) : (
          <HiddenFigures />
        )}
      </WorkspacePage>
      {open?.content && <FigureDetails content={open.content} detail={detail} onClose={() => setDetail(null)} />}
      {presenting && open?.content && <PresentView content={open.content} draft={isDraft} version={edition.version} issuedOn={edition.issued_at} logo={logo} onClose={() => setPresenting(false)} />}
      {previewing && (
        <PdfPreview
          org={org}
          report={report.uuid}
          edition={edition.uuid}
          title={`${title}, ${editionName(edition)}`}
          onClose={() => {
            setPreviewing(false)
            if (asked.has("pdf")) setAsked({}, { replace: true })
          }}
        />
      )}
      {sending && (
        <SendDialog
          org={org}
          report={report}
          edition={edition}
          onPeople={() => {
            setSending(false)
            setChoosingPeople(true)
          }}
          onClose={() => setSending(false)}
        />
      )}
      {choosingPeople && (
        <RecipientsDialog
          org={org}
          report={report}
          onClose={() => {
            setChoosingPeople(false)
            setSending(true)
          }}
        />
      )}
      {scheduling && <ScheduleDialog org={org} report={report} onClose={() => setScheduling(false)} />}
      {sharing && <ShareReport org={org} report={report} onClose={() => setSharing(false)} />}
      {choosing && mayEdit(report) && <PrepareDialog org={org} report={report} onClose={() => setChoosing(false)} />}
      <Confirm
        open={correcting}
        title={`Correct ${periodLabel(edition)}?`}
        description={`This makes a draft of version ${edition.version + 1} with your words, and reads the figures again. Version ${edition.version} stays as it is. Once you issue the new one, it is marked as replaced.`}
        action={`Make version ${edition.version + 1}`}
        destructive={false}
        onClose={() => setCorrecting(false)}
        onConfirm={() => correct.mutateAsync(undefined)}
      />
      <Confirm
        open={deleting}
        title={`Delete ${editionName(edition)}?`}
        description="The pages and the PDF of this edition are deleted. This cannot be undone. The report and its other editions stay."
        action="Delete edition"
        onClose={() => setDeleting(false)}
        onConfirm={async () => {
          await api.deleteReportEdition(org, report.uuid, edition.uuid)
          toast.success("Deleted the edition")
          navigate(reportsPath(org, report.uuid), { replace: true })
          await cache.invalidateQueries({ queryKey: ["report", org, report.uuid], exact: true })
          void cache.invalidateQueries({ queryKey: ["reports", org] })
        }}
      />
    </>
  )
}

/** The page that is being read, as the pages scroll by, and the way to another one. */
function useReading(count: number) {
  const list = useRef<HTMLOListElement>(null)
  const [at, setAt] = useState(0)
  /** While the pages move to the one that was pressed, which stays the chosen one however near the end it is. */
  const going = useRef<ReturnType<typeof setTimeout> | null>(null)
  const arrive = (after: number) => {
    if (going.current) clearTimeout(going.current)
    going.current = setTimeout(() => (going.current = null), after)
  }
  useEffect(() => {
    if (!count) return
    const read = () => {
      if (going.current) return arrive(150)
      const pages = [...(list.current?.children ?? [])].map((page) => page.getBoundingClientRect())
      if (!pages.length) return
      // The last page is too near the end to come to the upper part of the window.
      const ended = pages[0].top < 0 && pages[pages.length - 1].bottom <= window.innerHeight
      setAt(ended ? pages.length - 1 : Math.max(0, pages.filter((page) => page.top <= window.innerHeight * 0.35).length - 1))
    }
    // Who scrolls by hand meanwhile goes on from there.
    const stop = () => {
      if (going.current) clearTimeout(going.current)
      going.current = null
    }
    const hands = ["wheel", "touchstart", "pointerdown", "keydown"]
    const options = { passive: true, capture: true }
    document.addEventListener("scroll", read, options)
    for (const hand of hands) document.addEventListener(hand, stop, options)
    return () => {
      document.removeEventListener("scroll", read, options)
      for (const hand of hands) document.removeEventListener(hand, stop, options)
      stop()
    }
  }, [count])
  const goTo = (id: string) => {
    const page = list.current?.querySelector(`[data-page="${CSS.escape(id)}"]`)
    if (!page) return
    arrive(300)
    setAt([...list.current!.children].indexOf(page))
    page.scrollIntoView({ behavior: window.matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth", block: "start" })
  }
  return { list, at, goTo }
}

/** A draft for a person who may not see devices (FR-037). */
export const HiddenFigures = () => (
  <Panel>
    <EmptyState inset icon={<FileTextIcon />} title="You cannot see the figures of this draft" description="They come from devices you may not see. Once the edition is issued, you can read it here." />
  </Panel>
)
