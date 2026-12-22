import { useState } from "react"
import { Link, useParams } from "react-router-dom"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { BotIcon, ExternalLinkIcon, ShieldAlertIcon } from "lucide-react"
import { toast } from "sonner"
import type { AgentReview, AgentReviewProposal, DashboardView, DashboardWidget } from "@iot-os/api-client"
import { Alert, AlertDescription, AlertTitle } from "@iot-os/ui/components/alert"
import { Badge } from "@iot-os/ui/components/badge"
import { Button } from "@iot-os/ui/components/button"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { PageHeader } from "@iot-os/ui/components/page-header"
import { Panel, PanelContent, PanelDescription, PanelHeader, PanelTitle } from "@iot-os/ui/components/panel"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@iot-os/ui/components/sheet"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { Status } from "@iot-os/ui/components/status-mark"
import { RequestError } from "../components/forms"
import { DashboardGrid } from "../dashboards/DashboardGrid"
import { api } from "../lib/api"

/**
 * What an AI agent prepared, for the person who asked it (spec 004 User Story 5): each
 * proposal with its checks, a read-only preview, and Apply or Discard. Nothing an agent
 * prepares changes anything until it is applied here. Titles, summaries and names come
 * from the agent and are shown as text.
 */
export default function ReviewPage() {
  const { organizationUuid: org = "", group = "" } = useParams()
  const client = useQueryClient()
  const review = useQuery({ queryKey: ["agent-review", org, group], queryFn: () => api.agentReview(org, group) })
  const [previewing, setPreviewing] = useState<AgentReviewProposal | null>(null)
  const refresh = () => client.invalidateQueries({ queryKey: ["agent-review", org, group] })
  const applyOne = useMutation({
    mutationFn: (proposal: AgentReviewProposal) => api.applyAgentProposal(org, group, proposal.uuid, proposal.content_hash),
    onSuccess: () => toast.success("Applied"),
    onSettled: refresh,
  })
  const discardOne = useMutation({
    mutationFn: (proposal: AgentReviewProposal) => api.discardAgentProposal(org, group, proposal.uuid),
    onSuccess: () => toast.success("Discarded"),
    onSettled: refresh,
  })
  const applyAll = useMutation({
    mutationFn: (proposals: AgentReviewProposal[]) =>
      api.applyAgentReview(org, group, proposals.map((proposal) => ({ uuid: proposal.uuid, content_hash: proposal.content_hash }))),
    onSuccess: (result) => {
      if (result.failed) toast.error(`Applied ${result.applied.length}. Stopped at one: ${result.failed.message}`)
      else toast.success(result.applied.length === 1 ? "Applied" : `Applied ${result.applied.length}`)
    },
    onSettled: refresh,
  })
  const discardAll = useMutation({
    mutationFn: () => api.discardAgentReview(org, group),
    onSuccess: () => toast.success("Discarded"),
    onSettled: refresh,
  })
  const busy = applyOne.isPending || discardOne.isPending || applyAll.isPending || discardAll.isPending
  const data: AgentReview | undefined = review.data
  const ready = data?.proposals.filter((proposal) => proposal.status === "open" && !proposal.blocking) ?? []
  const open = data?.proposals.filter((proposal) => proposal.status === "open") ?? []

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title={data?.title ?? "Review"}
        actions={
          open.length > 0 ? (
            <>
              <Button variant="outline" disabled={busy} onClick={() => discardAll.mutate()}>
                Discard all
              </Button>
              <Button disabled={busy || ready.length === 0} onClick={() => applyAll.mutate(ready)}>
                {applyAll.isPending ? "Applying…" : ready.length === open.length || ready.length === 0 ? "Apply all" : `Apply ${ready.length} ready`}
              </Button>
            </>
          ) : undefined
        }
      />
      <RequestError error={review.error ?? applyOne.error ?? discardOne.error ?? applyAll.error ?? discardAll.error} />
      {review.isPending && <Skeleton className="h-40 w-full" />}
      {data && (
        <Alert>
          <ShieldAlertIcon />
          <AlertTitle>
            {data.agent?.name ?? "An agent"} prepared these <RelativeTime at={data.created_at} />
          </AlertTitle>
          <AlertDescription>
            Nothing has changed yet. Preview each one, then apply what you want. Names and descriptions come from the agent.
          </AlertDescription>
        </Alert>
      )}
      {data && data.proposals.length === 0 && <EmptyState icon={<BotIcon />} title="Nothing was prepared" />}
      {data?.proposals.map((proposal) => (
        <Panel key={proposal.uuid}>
          <PanelHeader>
            <PanelTitle className="flex flex-wrap items-center gap-2">
              <span>{proposal.dashboard.name ?? "Dashboard"}</span>
              <Badge variant="secondary">{proposal.dashboard.uuid ? "Change" : proposal.dashboard.copy_of ? "Copy" : "New dashboard"}</Badge>
              <Status value={proposal.status} />
            </PanelTitle>
            <PanelDescription>{proposal.summary}</PanelDescription>
          </PanelHeader>
          <PanelContent className="flex flex-col gap-3">
            <p className="text-meta text-muted-foreground">
              {proposal.dashboard.panels} {proposal.dashboard.panels === 1 ? "panel" : "panels"} ·{" "}
              {proposal.dashboard.devices.length} {proposal.dashboard.devices.length === 1 ? "device" : "devices"}
              {proposal.dashboard.devices.length > 0 &&
                `: ${proposal.dashboard.devices
                  .slice(0, 6)
                  .map((device) => device.name ?? "Unnamed device")
                  .join(", ")}${proposal.dashboard.devices.length > 6 ? "…" : ""}`}
            </p>
            {proposal.diagnostics.length > 0 && (
              <ul className="flex flex-col gap-1 text-body">
                {proposal.diagnostics.map((diagnostic, index) => (
                  <li key={index} className={diagnostic.severity === "error" ? "text-destructive" : "text-muted-foreground"}>
                    {diagnostic.severity === "error" ? "Must fix: " : "Note: "}
                    {diagnostic.message}
                  </li>
                ))}
              </ul>
            )}
            {proposal.dashboard.omitted_panels.length > 0 && (
              <p className="text-meta text-muted-foreground">
                Left out of this copy: {proposal.dashboard.omitted_panels.map((panel) => panel.title).join(", ")}
              </p>
            )}
            <div className="flex flex-wrap gap-2">
              <Button variant="outline" size="sm" onClick={() => setPreviewing(proposal)}>
                Preview
              </Button>
              {proposal.status === "open" && (
                <>
                  <Button size="sm" disabled={busy || proposal.blocking} onClick={() => applyOne.mutate(proposal)}>
                    Apply
                  </Button>
                  <Button variant="ghost" size="sm" disabled={busy} onClick={() => discardOne.mutate(proposal)}>
                    Discard
                  </Button>
                </>
              )}
              {proposal.result && (
                <Button variant="link" size="sm" asChild>
                  <Link to={`/organizations/${org}/dashboards/${proposal.result.dashboard_uuid}`}>
                    Open dashboard <ExternalLinkIcon />
                  </Link>
                </Button>
              )}
            </div>
            {proposal.status === "expired" && (
              <p className="text-meta text-muted-foreground">
                Expired <RelativeTime at={proposal.expires_at} />, or the dashboard changed since. Ask the agent to prepare it again.
              </p>
            )}
          </PanelContent>
        </Panel>
      ))}
      <PreviewSheet org={org} group={group} proposal={previewing} onClose={() => setPreviewing(null)} />
    </div>
  )
}

const previewView: DashboardView = { range: { mode: "relative", preset: "6h" }, timezone: "browser", refresh: 0 }

function PreviewSheet({
  org,
  group,
  proposal,
  onClose,
}: {
  org: string
  group: string
  proposal: AgentReviewProposal | null
  onClose: () => void
}) {
  const preview = useQuery({
    queryKey: ["agent-proposal-preview", org, group, proposal?.uuid],
    queryFn: () => api.agentProposalPreview(org, group, proposal!.uuid),
    enabled: proposal !== null,
  })
  const layouts = preview.data && !Array.isArray(preview.data.layouts) ? preview.data.layouts : {}
  return (
    <Sheet open={proposal !== null} onOpenChange={(open) => !open && onClose()}>
      <SheetContent className="flex flex-col gap-4 overflow-y-auto data-[side=right]:w-full data-[side=right]:sm:max-w-5xl">
        <SheetHeader>
          <SheetTitle>{preview.data?.name ?? proposal?.dashboard.name ?? "Preview"}</SheetTitle>
          <SheetDescription>As it would look once applied, with live readings. Controls send nothing here.</SheetDescription>
        </SheetHeader>
        <div className="px-4 pb-4">
          <RequestError error={preview.error} />
          {preview.isPending && <Skeleton className="h-64 w-full" />}
          {preview.data && (
            <DashboardGrid
              org={org}
              widgets={preview.data.widgets as DashboardWidget[]}
              layouts={layouts}
              view={previewView}
              preview
            />
          )}
        </div>
      </SheetContent>
    </Sheet>
  )
}
