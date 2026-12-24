import { createContext, useContext, useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ApiError } from "@iot-os/api-client"
import type {
  AssistantAudience,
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
import { errorMessage } from "../../components/forms"
import { api } from "../../lib/api"
import { usePortalOrigin } from "../../lib/portal-origin"
import { useDirtyContext } from "../../lib/unsaved"
import { newTicketPath } from "../../support/model"
import { useAssistant, useOpenDashboard } from "../session"
import { Decided } from "./Decided"
import { WorkLink } from "./WorkLink"

/*
 * Dashboards the conversation saves or changes (spec 045 US5). What only the person sees is
 * saved already, a change others see waits here, and panels for a dashboard that is being
 * edited go to its draft.
 */

type Change = Extract<AssistantDashboardProposal, { section: "dashboard_change" }>
type Panels = Extract<AssistantDashboardProposal, { section: "dashboard_panels" }>

/** On a page of its own the conversation can show a dashboard beside it. Null where it cannot. */
export const BesideContext = createContext<{ shown: string | null; show: (dashboard: string) => void } | null>(null)

const list = (items: string[]) => new Intl.ListFormat("en", { type: "conjunction" }).format(items)
/** The usual words for a conflict are about a form that was kept, and there is none here. */
const whyNot = (error: unknown) =>
  (error instanceof ApiError && error.status === 409 && (error.payload as { message?: string } | null)?.message) || errorMessage(error)
const did = { added: "Added", changed: "Changed", removed: "Removed" }
const will = { added: "Add", changed: "Change", removed: "Remove" }

function What({ change, created = false, words = will }: { change: AssistantDashboardChange; created?: boolean; words?: typeof did }) {
  return (
    <div className="flex basis-full flex-col gap-2 text-body">
      <ul aria-label={created ? "Panels" : "What changes"} className="flex flex-col gap-0.5">
        {change.renamed && <li>{words === did ? "Renamed" : "Rename"} to {change.dashboard.name}</li>}
        {change.panels.map((panel) => (
          <li key={`${panel.change} ${panel.id}`}>{created ? panel.title : `${words[panel.change]} ${panel.title}`}</li>
        ))}
      </ul>
      {change.left_out.length > 0 && (
        <div className="flex flex-col gap-0.5 border-l-2 pl-2.5 text-muted-foreground">
          <p className="font-medium text-foreground">Not on the dashboard</p>
          <ul aria-label="Not on the dashboard" className="flex flex-col gap-0.5">
            {change.left_out.map((part) => (
              <li key={part}>{part}</li>
            ))}
          </ul>
        </div>
      )}
    </div>
  )
}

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
      <What change={change} created={saved.created} words={did} />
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

/* ------------------------------------------------------ what waits for them */

const audienceWords = (audience: AssistantAudience, organization: string) =>
  audience.everyone
    ? `Everyone in ${organization} can open this dashboard and will see the change.`
    : `${list([...audience.people, ...audience.roles.map((role) => `everyone with the ${role} role`)])} can open this dashboard and will see the change.`

function useDecide(proposal: AssistantDashboardProposal) {
  const { org, selected, perform, refresh, requestId } = useAssistant()
  return (decision: "approve" | "reject", done?: () => Promise<void> | void) =>
    perform(async () => {
      try {
        await api.assistantDecision(org, selected!, proposal.id, {
          decision,
          content_hash: proposal.content_hash,
          request_id: requestId(`${proposal.id}:${decision}`),
        })
        await done?.()
      } catch (reason) {
        throw new Error(whyNot(reason))
      } finally {
        // Refused, it may be one that no longer fits: the conversation says so.
        await refresh()
      }
    })
}

function WaitingChange({ proposal, change }: { proposal: Change; change: AssistantDashboardChange & { audience?: AssistantAudience } }) {
  const { org, organizationName, busy, active, availability } = useAssistant()
  const { dirty } = useDirtyContext()
  const cache = useQueryClient()
  const decide = useDecide(proposal)
  const locked = busy || active || !availability?.enabled
  return (
    <ActionCard
      role="group"
      aria-label={`Change to ${change.dashboard.name}`}
      icon={LayoutDashboardIcon}
      label="Not saved yet"
      title={`Change ${change.dashboard.name}?`}
      description={change.audience && audienceWords(change.audience, organizationName)}
    >
      <What change={change} />
      <Button
        size="sm"
        disabled={locked || dirty}
        onClick={() =>
          void decide("approve", async () => {
            toast.success(`${change.dashboard.name} saved`)
            await cache.invalidateQueries({ queryKey: ["dashboards", org] })
            await cache.invalidateQueries({ queryKey: ["dashboard", org, change.dashboard.uuid] })
          })
        }
      >
        Save change
      </Button>
      <Button size="sm" variant="outline" disabled={locked} onClick={() => void decide("reject")}>
        Dismiss
      </Button>
    </ActionCard>
  )
}

function WaitingPanels({ proposal, change }: { proposal: Panels; change: Exclude<Panels["changes"], []> }) {
  const { org, busy, active, availability } = useAssistant()
  const open = useOpenDashboard()
  const decide = useDecide(proposal)
  const locked = busy || active || !availability?.enabled
  const here = open?.uuid === change.dashboard.uuid ? open : null
  const count = change.widgets.length
  return (
    <ActionCard
      role="group"
      aria-label={`Panels for ${change.dashboard.name}`}
      icon={LayoutDashboardIcon}
      label="For your draft"
      title={`Add ${count === 1 ? "a panel" : `${count} panels`} to ${change.dashboard.name}`}
      description="They join the changes you have not saved. Nothing is saved until you save the dashboard."
    >
      <What change={change} />
      {here ? (
        <Button size="sm" disabled={locked} onClick={() => void decide("approve", () => here.add(change.widgets))}>
          Add to your draft
        </Button>
      ) : (
        <Button size="sm" asChild>
          <WorkLink to={dashboardPath(org, change.dashboard.uuid!)}>Open the dashboard to add {count === 1 ? "it" : "them"}</WorkLink>
        </Button>
      )}
      <Button size="sm" variant="outline" disabled={locked} onClick={() => void decide("reject")}>
        Dismiss
      </Button>
    </ActionCard>
  )
}

/* ------------------------------------------------------ in the conversation */

/** A dashboard proposal where it belongs in the conversation: what waits comes last. */
export function dashboardItems(proposals: AssistantDashboardProposal[]) {
  const items: { id: string; at: string | undefined; content: ReactNode }[] = []
  for (const proposal of proposals) {
    // Emptied by the server when the person may no longer open the dashboard.
    if (Array.isArray(proposal.changes)) continue
    const name = proposal.changes.dashboard.name
    const waits = proposal.status === "pending"
    let content: ReactNode
    if (proposal.section === "dashboard_change")
      content = waits ? (
        <WaitingChange proposal={proposal} change={proposal.changes} />
      ) : proposal.status === "applied" && proposal.result ? (
        <SavedDashboard proposal={proposal} change={proposal.changes} saved={proposal.result} />
      ) : null
    else
      content = waits ? (
        <WaitingPanels proposal={proposal} change={proposal.changes} />
      ) : proposal.status === "applied" ? (
        <Decided applied text={`Added ${list(proposal.changes.panels.map((panel) => panel.title))} to your draft of ${name}`} />
      ) : null
    items.push({
      id: proposal.id,
      at: waits ? undefined : proposal.created_at,
      content: content ?? (
        <Decided applied={false} text={proposal.status === "dismissed" ? `Dismissed a change to ${name}` : `A change to ${name} was not saved`} />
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
