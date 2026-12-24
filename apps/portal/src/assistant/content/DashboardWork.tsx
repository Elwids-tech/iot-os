import { useContext, useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import type {
  AssistantDashboardChange,
  AssistantDashboardProposal,
  AssistantDashboardSaved,
  AssistantFeatureRequest,
  Dashboard,
} from "@iot-os/api-client"
import { ActionCard } from "@iot-os/ui/components/action-card"
import { Button } from "@iot-os/ui/components/button"
import { LayoutDashboardIcon, LightbulbIcon } from "lucide-react"
import { useLocation } from "react-router-dom"
import { toast } from "sonner"
import { dashboardPath } from "../../dashboards/model"
import { ShareDialog } from "../../dashboards/ShareDialog"
import { api } from "../../lib/api"
import { usePortalOrigin } from "../../lib/portal-origin"
import { newTicketPath } from "../../support/model"
import { useAssistant, useOpenDashboard } from "../session"
import { BesideContext, DraftCard, useDecide, What, whyNot } from "./DashboardDraft"
import { Decided } from "./Decided"
import { list, waits } from "./draftWords"
import { WorkLink } from "./WorkLink"

/*
 * Dashboards the conversation works on (spec 045 US5): what the person saved of its drafts,
 * and panels for a dashboard that is being edited, which go into the person's own draft. The
 * assistant's draft is in DashboardDraft.
 */

type Change = Extract<AssistantDashboardProposal, { section: "dashboard_change" }>
type Panels = Extract<AssistantDashboardProposal, { section: "dashboard_panels" }>

/* ------------------------------------------------------- a saved dashboard */

/** Who can open it, in one line. */
export function DashboardAccess({ dashboard }: { dashboard: Dashboard }) {
  const { org, organizationName } = useAssistant()
  const session = useQuery({ queryKey: ["session"], queryFn: () => api.me(), staleTime: 60000 })
  const settings = useQuery({
    queryKey: ["dashboard-access", org, dashboard.uuid],
    queryFn: () => api.dashboardAccess(org, dashboard.uuid),
    enabled: dashboard.access === "restricted" && Boolean(dashboard.abilities?.share),
    staleTime: 30000,
  })
  if (dashboard.access !== "restricted") return <>Everyone in {organizationName} can open it.</>
  const owner = dashboard.created_by !== null && dashboard.created_by === session.data?.id ? "you" : (dashboard.created_by_name ?? "its owner")
  if (settings.data?.shares.length) return <>Shared with {list(settings.data.shares.map((share) => share.name))}.</>
  if (settings.data) return <>Only {owner} and people who manage dashboards can open it.</>
  return <>Only the people it is shared with can open it.</>
}

/** Takes the assistant's change back, while no later version is saved. */
export function UndoChange({ dashboard, saved }: { dashboard: Dashboard; saved: AssistantDashboardSaved | null | undefined }) {
  const { org } = useAssistant()
  const cache = useQueryClient()
  const undo = useMutation({
    mutationFn: () => api.restoreDashboardRevision(org, dashboard.uuid, dashboard.revision - 1, dashboard.revision),
    onSuccess: (next) => {
      cache.setQueryData(["dashboard", org, dashboard.uuid], next)
      toast.success(`${next.name} is as it was before the change`)
    },
    onError: (error) => toast.error(whyNot(error)),
    onSettled: async () => {
      await cache.invalidateQueries({ queryKey: ["dashboards", org] })
      await cache.invalidateQueries({ queryKey: ["dashboard", org, dashboard.uuid] })
    },
  })
  if (!saved || saved.created || saved.revision !== dashboard.revision || !dashboard.abilities?.edit) return null
  return (
    <Button size="sm" variant="outline" disabled={undo.isPending} onClick={() => undo.mutate()}>
      Undo this change
    </Button>
  )
}

/** Opens Share for the person, who decides everything in it. */
export function ShareDashboard({ dashboard }: { dashboard: Dashboard }) {
  const { org } = useAssistant()
  const cache = useQueryClient()
  const origin = usePortalOrigin(org)
  const [open, setOpen] = useState(false)
  if (!dashboard.abilities?.share || dashboard.archived_at) return null
  return (
    <>
      <Button size="sm" variant="outline" onClick={() => setOpen(true)}>
        Share
      </Button>
      {open && (
        <ShareDialog
          org={org}
          dashboard={dashboard}
          link={`${origin}${dashboardPath(org, dashboard.uuid)}`}
          onClose={() => setOpen(false)}
          onSaved={() => {
            for (const key of ["dashboard", "dashboard-access"]) void cache.invalidateQueries({ queryKey: [key, org, dashboard.uuid] })
            void cache.invalidateQueries({ queryKey: ["dashboards", org] })
          }}
        />
      )}
    </>
  )
}

function SavedDashboard({ proposal, change, saved }: { proposal: Change; change: AssistantDashboardChange; saved: AssistantDashboardSaved }) {
  const { org } = useAssistant()
  const beside = useContext(BesideContext)
  // The list, not the dashboard itself: reading that one counts as opening it.
  const dashboards = useQuery({ queryKey: ["dashboards", org], queryFn: () => api.dashboards(org) })
  const dashboard = dashboards.data?.find((item) => item.uuid === saved.dashboard_uuid)
  const current = dashboard?.revision === saved.revision
  return (
    <ActionCard
      role="group"
      aria-label={`${saved.created ? "Saved" : "Changed"} ${saved.name}`}
      icon={LayoutDashboardIcon}
      label={saved.created ? "Dashboard saved" : `Dashboard changed · version ${saved.revision}`}
      title={saved.name}
      description={
        dashboard ? (
          current ? (
            <DashboardAccess dashboard={dashboard} />
          ) : (
            "A later version is saved."
          )
        ) : dashboards.data ? (
          "It was deleted or archived since, or you can’t open it now."
        ) : undefined
      }
    >
      <What change={change} created={saved.created} tense="did" />
      {dashboard && (
        <>
          {beside && beside.shown !== dashboard.uuid && (
            <Button size="sm" className="max-xl:hidden" onClick={() => beside.show(dashboard.uuid)}>
              Show beside
            </Button>
          )}
          <Button size="sm" variant={beside ? "outline" : "default"} asChild>
            <WorkLink to={dashboardPath(org, dashboard.uuid)} aria-label={`Open ${dashboard.name}`}>
              Open
            </WorkLink>
          </Button>
          <UndoChange dashboard={dashboard} saved={proposal.result} />
          {current && <ShareDashboard dashboard={dashboard} />}
        </>
      )}
    </ActionCard>
  )
}

/* ----------------------------------------------- panels for the open editor */

function WaitingPanels({ proposal, change }: { proposal: Panels; change: Exclude<Panels["changes"], []> }) {
  const { org, busy, active, availability } = useAssistant()
  const open = useOpenDashboard()
  const decide = useDecide(proposal)
  const locked = busy || active || !availability?.enabled
  const here = open?.uuid === change.dashboard.uuid ? open : null
  const adds = change.panels.filter((panel) => panel.change === "added").length
  const only = adds === change.panels.length
  const count = change.panels.length
  return (
    <ActionCard
      role="group"
      aria-label={`Panels for ${change.dashboard.name}`}
      icon={LayoutDashboardIcon}
      label="For your draft"
      title={`${only ? "Add" : "Change"} ${count === 1 ? "a panel" : `${count} panels`} ${only ? "to" : "in"} ${change.dashboard.name}`}
      description="They join the changes you have not saved. Nothing is saved until you save the dashboard."
    >
      <What change={change} />
      {here ? (
        <Button size="sm" disabled={locked} onClick={() => void decide("approve", () => here.take(change))}>
          {only ? "Add to your draft" : "Put into your draft"}
        </Button>
      ) : (
        <Button size="sm" asChild>
          <WorkLink to={dashboardPath(org, change.dashboard.uuid!)}>Open the dashboard to {only ? "add" : "change"} {count === 1 ? "it" : "them"}</WorkLink>
        </Button>
      )}
      <Button size="sm" variant="outline" disabled={locked} onClick={() => void decide("reject")}>
        Discard
      </Button>
    </ActionCard>
  )
}

/** "Added A and B to", or "Changed A and removed B in". */
function intoDraft({ panels }: AssistantDashboardChange) {
  const said = (["added", "changed", "removed"] as const).flatMap((change) => {
    const names = panels.filter((panel) => panel.change === change).map((panel) => panel.title)
    return names.length ? [`${change} ${list(names)}`] : []
  })
  const text = list(said)
  return `${text.charAt(0).toUpperCase()}${text.slice(1)} ${panels.every((panel) => panel.change === "added") ? "to" : "in"}`
}

/* ------------------------------------------------------ in the conversation */

/** A dashboard proposal where it belongs in the conversation: what waits comes last. */
export function dashboardItems(proposals: AssistantDashboardProposal[]) {
  const items: { id: string; at: string | undefined; content: ReactNode }[] = []
  for (const [at, proposal] of proposals.entries()) {
    // Emptied by the server when the person may no longer open the dashboard.
    if (Array.isArray(proposal.changes)) continue
    // A draft the next one went on from says nothing more.
    if (proposal.status === "superseded" && proposals.slice(at + 1).some((later) => later.section === proposal.section && later.subject_id === proposal.subject_id)) continue
    const name = proposal.changes.dashboard.name
    const pending = proposal.status === "pending"
    let content: ReactNode
    if (proposal.section === "dashboard_change")
      content = waits(proposal) ? (
        <DraftCard key={proposal.subject_id ?? proposal.id} draft={proposal} />
      ) : proposal.status === "applied" && proposal.result ? (
        <SavedDashboard proposal={proposal} change={proposal.changes} saved={proposal.result} />
      ) : null
    else
      content = pending ? (
        <WaitingPanels proposal={proposal} change={proposal.changes} />
      ) : proposal.status === "applied" ? (
        <Decided applied text={`${intoDraft(proposal.changes)} your draft of ${name}`} />
      ) : null
    items.push({
      id: proposal.id,
      at: pending ? undefined : proposal.created_at,
      content: content ?? (
        <Decided applied={false} text={proposal.status === "dismissed" ? `Discarded a draft of ${name}` : `A draft of ${name} was not saved`} />
      ),
    })
  }
  return items
}

/** What the person wanted and no panel does: theirs to edit and send, or to leave. */
export function FeatureRequest({ request }: { request: AssistantFeatureRequest }) {
  const { org, visit } = useAssistant()
  const { pathname } = useLocation()
  return (
    <ActionCard icon={LightbulbIcon} label="Not possible yet" title={request.title} description={request.body}>
      <Button
        size="sm"
        variant="outline"
        onClick={() => visit(newTicketPath(org, "feature_request", pathname), { draft: { title: request.title, body: request.body } })}
      >
        Review and send as a request
      </Button>
    </ActionCard>
  )
}
