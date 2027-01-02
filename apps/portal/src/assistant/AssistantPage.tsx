import { lazy, Suspense, useEffect, useState } from "react"
import { Link, useParams } from "react-router-dom"
import { useQuery } from "@tanstack/react-query"
import type { AdapterDirectory, AssistantDetail, OrganizationOverview } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@iot-os/ui/components/card"
import { PageHeader } from "@iot-os/ui/components/page-header"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import { formatAge } from "@iot-os/ui/lib/format"
import { statusOf } from "@iot-os/ui/lib/status"
import { cn } from "@iot-os/ui/lib/utils"
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile"
import { ArrowRightIcon, HistoryIcon, PanelRightIcon, PencilIcon, SquarePenIcon, Trash2Icon } from "lucide-react"
import { useDeviceOrganization } from "../devices/shared"
import { api } from "../lib/api"
import { Composer, PrivacyNote } from "./Composer"
import { BesideContext } from "./content/DashboardDraft"
import { waits } from "./content/draftWords"
import { reportWaits } from "./content/reportWords"
import { SetupProgress } from "./content/SetupProgress"
import { Conversation } from "./Conversation"
import { DraftBeside } from "./DraftBeside"
import { ConversationMenu, History, useConversationChanges } from "./History"
import { useAssistant } from "./session"
import { suggestionIcons, useMayReport, useSuggestion } from "./SuggestionList"
import { startTasks } from "./suggestions"
import { Welcome } from "./Welcome"
import { WorkingOn } from "./WorkingOn"
import { dashboardProposals, latestSubject, reportProposals } from "./work"

// The dashboard panels come with it, which most conversations do not need.
const DashboardBeside = lazy(() => import("./DashboardBeside"))
const ReportDraftBeside = lazy(() => import("./ReportBeside").then((module) => ({ default: module.ReportDraftBeside })))
const ReportBeside = lazy(() => import("./ReportBeside").then((module) => ({ default: module.ReportBeside })))

/** The drafts that wait and what was saved, in the order they were made. */
function shownWork(detail: AssistantDetail | null) {
  const [boards, reports] = [dashboardProposals(detail), reportProposals(detail)]
  const order = new Map(detail?.proposals.map((item, at) => [item.id, at]))
  const inOrder = <T extends { id: string }>(items: T[]) => items.sort((a, b) => order.get(a.id)! - order.get(b.id)!)
  return {
    drafts: inOrder([...boards.filter(waits), ...reports.filter(reportWaits)]),
    saves: inOrder([
      ...boards.flatMap((item) => (item.section === "dashboard_change" && item.status === "applied" && item.result && !Array.isArray(item.changes) ? [{ id: item.id, shown: item.result.dashboard_uuid, revision: item.result.revision, board: item.result, report: null }] : [])),
      ...reports.flatMap((item) => (item.status === "applied" && item.result && !Array.isArray(item.changes) ? [{ id: item.id, shown: item.result.report_uuid, revision: item.result.revision, board: null, report: item.result }] : [])),
    ]),
  }
}

/**
 * The assistant on a page of its own (spec 045): every conversation on the left, the open
 * one in the middle and, on the right, the dashboard or report it drafted or saved, or the steps of the
 * data source being set up. It is the same conversation that docks beside any other page.
 */
export default function AssistantPage() {
  const { conversation } = useParams()
  const session = useAssistant()
  const { detail, selected, sending, queued, draft, dock } = session
  // Phones and narrow windows show the list or the conversation, not both.
  const [listing, setListing] = useState(false)
  useEffect(() => {
    if ((conversation ?? null) !== session.selected) session.open(conversation ?? null)
  }, [conversation])

  const phone = useIsMobile()
  const changes = useConversationChanges()
  const latest = latestSubject(detail)
  const setup = latest?.kind === "onboarding" && latest.target && latest.allowed && !latest.removed ? latest : null
  const fresh = !selected && !sending && !queued
  // The draft that waits stands beside the conversation, or else what was saved last,
  // until it is closed. The next draft or save shows itself again.
  const { drafts, saves } = shownWork(detail)
  const saved = saves.at(-1)
  const latestDraft = drafts.at(-1)
  const at = latestDraft?.id ?? (saved ? `${saved.shown} ${saved.revision}` : "")
  const [beside, setBeside] = useState<{ at: string; shown: string | null } | null>(null)
  const shown = beside?.at === at ? beside.shown : (latestDraft?.id ?? saved?.shown ?? null)
  const show = (what: string | null) => setBeside({ at, shown: what })
  const draftShown = drafts.find((item) => item.id === shown)
  const reportShown = saves.findLast((save) => save.shown === shown)?.report
  return (
    <BesideContext.Provider value={{ shown, show }}>
      {phone ? (
        // One row: the earlier conversations, a new one, and the rest behind More actions.
        <PageHeader
          title="Assistant"
          phoneAction={false}
          phoneTools={
            <>
              <Button variant="ghost" size="icon-sm" aria-label="All conversations" aria-expanded={listing} onClick={() => setListing((open) => !open)}>
                <HistoryIcon />
              </Button>
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label="New conversation"
                disabled={fresh && !listing}
                onClick={() => {
                  session.open(null)
                  setListing(false)
                }}
              >
                <SquarePenIcon />
              </Button>
            </>
          }
          actions={
            changes && !listing && (
              <>
                <Button variant="ghost" size="sm" onClick={changes.rename}>
                  <PencilIcon data-icon="inline-start" />
                  Rename conversation
                </Button>
                <Button variant="ghost" size="sm" className="text-destructive hover:text-destructive" disabled={!changes.removable} onClick={changes.remove}>
                  <Trash2Icon data-icon="inline-start" />
                  Delete conversation
                </Button>
              </>
            )
          }
        />
      ) : (
        <PageHeader title="Assistant" />
      )}
      {phone && changes?.dialogs}
      <div className="flex min-h-0 flex-1">
        <History
          phone={phone}
          className={cn("shrink-0 border-r lg:flex lg:w-64", listing ? "flex w-full" : "hidden", shown && !listing && "xl:max-2xl:hidden")}
          onOpen={(id) => {
            session.open(id)
            setListing(false)
          }}
        />
        <div className={cn("min-h-0 min-w-0 flex-1 flex-col lg:flex", listing ? "hidden" : "flex")}>
          {phone ? (
            // The header says where this is; the line under it, what the conversation works on.
            <div className="px-4 pb-1 empty:hidden">
              {!fresh && <h2 className="sr-only">{detail?.title ?? "New conversation"}</h2>}
              <WorkingOn />
            </div>
          ) : (
            <div className={cn("flex items-start gap-2 px-4 py-2", fresh ? "lg:hidden" : "border-b")}>
              <Button variant="outline" size="icon-sm" className={cn("lg:hidden", shown && "xl:max-2xl:inline-flex")} aria-label="All conversations" title="All conversations" onClick={() => setListing((open) => !open)}>
                <HistoryIcon />
              </Button>
              <div className="flex min-w-0 flex-1 flex-col gap-0.5 self-center">
                {!fresh && <h2 className="truncate text-heading">{detail?.title ?? "New conversation"}</h2>}
                {/* The steps stand beside the conversation where there is room, and in this line where there is not. */}
                {setup ? (
                  <>
                    <div className="xl:hidden"><WorkingOn /></div>
                    <div className="max-xl:hidden"><WorkingOn steps={false} /></div>
                  </>
                ) : (
                  <WorkingOn />
                )}
              </div>
              <Button variant="ghost" size="icon-sm" className="max-md:hidden" aria-label="Dock beside the page" title="Dock beside the page you came from" onClick={dock}>
                <PanelRightIcon />
              </Button>
              <ConversationMenu />
            </div>
          )}
          {fresh && !draft.work && !draft.evidence && !phone ? <Start /> : (
            // On a phone the message box keeps its place at the bottom, from the first question on.
            <Conversation
              wide
              start={draft.work ? <Welcome kind={draft.work.kind} uuid={draft.work.uuid} /> : phone && fresh ? <Start phone /> : null}
            />
          )}
        </div>
        {shown && (
          <aside aria-label={draftShown?.section === "report_change" || reportShown ? "Report" : "Dashboard"} className="hidden min-w-0 flex-1 flex-col border-l xl:flex">
            {draftShown?.section === "report_change" ? (
              <Suspense fallback={<Skeleton className="m-4 h-64" />}>
                <ReportDraftBeside key={draftShown.subject_id ?? draftShown.id} draft={draftShown} onClose={() => show(null)} />
              </Suspense>
            ) : draftShown ? (
              // The next draft of the same dashboard takes its place without starting over.
              <DraftBeside key={draftShown.subject_id ?? draftShown.id} draft={draftShown} onClose={() => show(null)} />
            ) : reportShown ? (
              <Suspense fallback={<Skeleton className="m-4 h-64" />}>
                <ReportBeside key={reportShown.edition_uuid} saved={reportShown} onClose={() => show(null)} />
              </Suspense>
            ) : (
              <Suspense fallback={<Skeleton className="m-4 h-64" />}>
                <DashboardBeside key={shown} dashboard={shown} saves={saves.flatMap((save) => (save.board && save.shown === shown ? [save.board] : []))} onClose={() => show(null)} />
              </Suspense>
            )}
          </aside>
        )}
        {setup && !shown && (
          <aside aria-label="Setup steps" className="hidden w-72 shrink-0 flex-col border-l xl:flex">
            <SetupProgress subject={setup} />
          </aside>
        )}
      </div>
    </BesideContext.Provider>
  )
}

/** A new conversation: the question, what is going on now, and work to start. On a phone the message box stands under it. */
function Start({ phone = false }: { phone?: boolean }) {
  const { org, organizationName, availability, availabilityError } = useAssistant()
  const choose = useSuggestion()
  const mayReport = useMayReport()
  // The same facts as Home, without asking the assistant.
  const overview = useQuery({ queryKey: ["overview", org], queryFn: () => api.overview(org), refetchInterval: 30000 })
  // Data sources, for those who find them in the menu.
  const { capabilities, query: organization } = useDeviceOrganization()
  const adapters = useQuery({
    queryKey: ["adapters", org],
    queryFn: () => api.deviceAdapters(org),
    enabled: capabilities.manage && organization.data?.capabilities?.features?.device_adapters === true,
    refetchInterval: 30000,
  })
  const now = overview.data ? rightNow(overview.data, adapters.data?.data ?? [], `/organizations/${encodeURIComponent(org)}`) : []
  return (
    <div className={cn(!phone && "min-h-0 flex-1 overflow-y-auto")}>
      <div className={cn("mx-auto flex w-full max-w-3xl flex-col", phone ? "gap-6" : "gap-7 px-4 py-6 md:py-12")}>
        <div className="flex flex-col gap-4">
          <div className="flex flex-col gap-1.5">
            <h2 className={phone ? "text-title" : "text-display"}>What can I help with?</h2>
            <p className="text-body text-muted-foreground">
              {phone ? (
                "Type @ to name a device or anything else. I draft changes for you to look at; nothing is saved, activated or sent without you."
              ) : (
                <>
                  Ask how something works, or describe what you want set up in {organizationName}. Type @ to name a device,
                  an automation or anything else. I draft changes for you to look at; nothing is saved, activated or sent
                  without you.
                </>
              )}
            </p>
          </div>
          {!phone && <Composer roomy />}
        </div>
        {now.length > 0 && (
          <section aria-label={`Right now in ${organizationName}`} className="flex flex-col gap-2.5">
            <h3 className="skin-label text-meta font-medium text-muted-foreground">Right now in {organizationName}</h3>
            <div className="grid gap-2.5 sm:grid-cols-3">
              {now.map((item) => (
                <Link key={item.id} to={item.to} className="group rounded-panel outline-none focus-visible:ring-2 focus-visible:ring-ring">
                  <Card size="sm" className="h-full transition-colors group-hover:bg-muted/40">
                    <CardHeader>
                      <CardTitle className="flex items-start gap-2">
                        <span className="mt-0.5"><StatusMark tone={item.tone} /></span>
                        <span className="line-clamp-2">{item.title}</span>
                      </CardTitle>
                      <CardDescription>{item.text}</CardDescription>
                    </CardHeader>
                    <CardContent className="mt-auto flex items-center gap-1 text-meta font-medium text-primary">
                      {item.action}
                      <ArrowRightIcon className="size-3.5" />
                    </CardContent>
                  </Card>
                </Link>
              ))}
            </div>
          </section>
        )}
        {availability?.enabled ? (
          <section aria-label="Or start with" className="flex flex-col gap-1">
            <h3 className="skin-label text-meta font-medium text-muted-foreground">Or start with</h3>
            <div className="grid gap-x-4 sm:grid-cols-2">
              {startTasks(availability.kinds, mayReport).map((item) => {
                const ItemIcon = suggestionIcons[item.icon]
                return (
                  <Button
                    key={item.id}
                    variant="ghost"
                    className="h-auto justify-start gap-3 rounded-none border-0 border-b border-border px-2 py-2.5 text-left whitespace-normal"
                    onClick={() => choose(item)}
                  >
                    <ItemIcon className="text-muted-foreground" />
                    <span className="min-w-0">
                      <span className="block text-body font-medium">{item.title}</span>
                      <span className="block text-meta font-normal text-muted-foreground">{item.description}</span>
                    </span>
                  </Button>
                )
              })}
            </div>
          </section>
        ) : (
          !availability && !availabilityError && <Skeleton className="h-40" />
        )}
        {phone && <p className="text-meta text-muted-foreground"><PrivacyNote /></p>}
      </div>
    </div>
  )
}

type Fact = { id: string; tone: "critical" | "warning"; title: string; text: string; action: string; to: string }
const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

/** Up to three things that wait for someone, the most pressing first. */
function rightNow(data: OrganizationOverview, adapters: AdapterDirectory["data"], base: string): Fact[] {
  const facts: Fact[] = data.alerts.latest_active
    .filter((alert) => !alert.acknowledged)
    .map((alert) => ({
      id: alert.uuid,
      tone: "critical",
      title: alert.workflow_name ?? "Alert",
      text: [alert.device_name, alert.activated_at && `active for ${formatAge(alert.activated_at)}`].filter(Boolean).join(" · "),
      action: "See the alert",
      to: `${base}/alerts/${alert.uuid}`,
    }))
  const stopped = (data.automations.failed ?? 0) + (data.automations.suspended ?? 0)
  if (data.devices.offline)
    facts.push({
      id: "offline",
      tone: "critical",
      title: count(data.devices.offline, "device is offline", "devices are offline"),
      text: "Its connection closed, or it stopped checking in.",
      action: "See the devices",
      to: `${base}/devices`,
    })
  for (const adapter of adapters) {
    const state = adapter.source_state && statusOf(adapter.source_state.state, "source")
    if (state?.tone !== "critical" && state?.tone !== "warning") continue
    facts.push({
      id: adapter.uuid,
      tone: state.tone,
      title: `${adapter.name} is not receiving as it should`,
      text: `Data source · ${adapter.source_state.label || state.label}`,
      action: "See the data source",
      to: `${base}/device-adapters/${adapter.uuid}`,
    })
  }
  if (stopped)
    facts.push({
      id: "automations",
      tone: "warning",
      title: count(stopped, "automation is not running", "automations are not running"),
      text: "It failed or was suspended.",
      action: "See the automations",
      to: `${base}/automation`,
    })
  if (data.discovery.pending)
    facts.push({
      id: "discovery",
      tone: "warning",
      title: count(data.discovery.pending, "new data source", "new data sources"),
      text: "Seen arriving, not yet set up.",
      action: "See what arrived",
      to: `${base}/discovery`,
    })
  return facts.slice(0, 3)
}
