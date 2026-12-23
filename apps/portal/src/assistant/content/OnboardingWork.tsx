import { useState } from "react"
import { useNavigate } from "react-router-dom"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import type { AdapterCandidate, AssistantSubject, OnboardingProposal, OnboardingState } from "@iot-os/api-client"
import { ActionCard } from "@iot-os/ui/components/action-card"
import { Button } from "@iot-os/ui/components/button"
import { MessageScrollerItem } from "@iot-os/ui/components/message-scroller"
import {
  ArrowRightIcon,
  CableIcon,
  FlaskConicalIcon,
  HistoryIcon,
  KeyRoundIcon,
  PowerIcon,
  RocketIcon,
  type LucideIcon,
} from "lucide-react"
import { ActivateAdapterDevice } from "../../adapters/ActivateDevice"
import { ProfilePublishCard, useProfileToPublish } from "../../adapters/ProfilePublishCard"
import { api } from "../../lib/api"
import { useDirtyContext } from "../../lib/unsaved"
import { useAssistant } from "../session"
import { draftProposals } from "../work"
import { AdapterProposalCard, AdapterProposalReview } from "./AdapterProposal"
import { ProfileSections } from "./ProfileSections"
import { WorkLink } from "./WorkLink"

type Step = NonNullable<OnboardingState["next_step"]>["step"]
/** Each step that is the person's: its name, where the adapter's page does it, and the setup item that ends it. */
const STEPS: Record<Step, { label: string; icon: LucideIcon; tab: string; done: string | null }> = {
  credentials: { label: "Enter credentials", icon: KeyRoundIcon, tab: "source", done: "connect" },
  secret: { label: "Create a webhook secret", icon: KeyRoundIcon, tab: "source", done: "connect" },
  test: { label: "Run tests", icon: FlaskConicalIcon, tab: "decoder", done: "deploy" },
  deploy: { label: "Deploy", icon: RocketIcon, tab: "deploy", done: "deploy" },
  activate: { label: "Activate devices", icon: PowerIcon, tab: "devices", done: "activate" },
  cursor: { label: "Choose where polling starts", icon: HistoryIcon, tab: "activity", done: null },
}

export const adapterPath = (org: string, uuid: string) =>
  `/organizations/${encodeURIComponent(org)}/device-adapters/${encodeURIComponent(uuid)}`

/** The data source a setup is about, read as its own page reads it, so both always agree. */
export const useSubjectAdapter = (org: string, uuid: string | undefined, watch: boolean) =>
  useQuery({
    queryKey: ["adapter", org, uuid],
    queryFn: () => api.deviceAdapter(org, uuid!),
    enabled: !!uuid,
    refetchInterval: watch ? 5000 : false,
  }).data

/**
 * What a device's setup waits for (spec 020): profile sections and adapter proposals to
 * review, the profile to publish, devices to activate and the next step, each done by the
 * person. It stays at the end of the conversation whatever else is asked in between.
 */
export function OnboardingWork({ subject, latest }: { subject: AssistantSubject; latest: boolean }) {
  const { org, selected, detail, availability, active, busy, fullPage, perform, refresh, requestId, send, visit, leave } = useAssistant()
  const cache = useQueryClient()
  const navigate = useNavigate()
  const { dirty } = useDirtyContext()
  const [review, setReview] = useState<OnboardingProposal | null>(null)
  const [activating, setActivating] = useState<AdapterCandidate | null>(null)
  const state = subject.state
  const bound = subject.target?.uuid
  const adapter = useSubjectAdapter(org, bound, latest)
  // Serials the running adapter decoded that no device owns yet: activated right here.
  const candidates = useQuery({
    queryKey: ["adapter-candidates", org, bound],
    queryFn: () => api.adapterCandidates(org, bound!),
    enabled: latest && !!bound && adapter?.status === "running",
    refetchInterval: 5000,
  })
  const waiting = (candidates.data ?? []).filter((item) => !item.device && !item.preview.retained)
  const sections = draftProposals(detail).filter((item) => item.subject_id === subject.id)
  // The profile its sections were saved to, which it needs published before a deployment.
  const drafted = sections.findLast((item) => item.result)?.result?.profile_uuid
  const publishable = useProfileToPublish(org, latest ? (drafted ?? detail?.profile_uuid) : null)
  const canEdit = availability?.kinds.onboarding ?? false
  const locked = busy || active || !canEdit || !availability?.enabled
  const proposals = detail?.adapter_proposals?.filter((item) => item.subject_id === subject.id && item.status === "pending") ?? []

  // A change is pinned to the draft revision it was made against: it can't be applied once
  // the draft moves on, but it can always be dismissed.
  const stale = (proposal: OnboardingProposal) => proposal.kind === "change" && proposal.draft_revision !== adapter?.draft_revision
  const blockedBy = (proposal: OnboardingProposal) =>
    proposal.kind !== "change" ? null : dirty ? ("dirty" as const) : stale(proposal) ? ("stale" as const) : null
  const outdated = adapter ? proposals.filter(stale) : []

  const decide = (proposal: OnboardingProposal, action: "apply" | "reject") =>
    perform(async () => {
      const result = await api.decideOnboardingProposal(org, selected!, proposal.uuid, {
        action,
        content_hash: proposal.content_hash,
        request_id: requestId(`${proposal.uuid}:${action}`),
      })
      setReview(null)
      if (result.adapter) {
        // The adapter's page reads this query, so an applied draft shows there at once.
        cache.setQueryData(["adapter", org, result.adapter.uuid], result.adapter)
        // Beside another page, the adapter's own page opens, where the next steps are.
        const path = adapterPath(org, result.adapter.uuid)
        if (action === "apply" && !fullPage && window.location.pathname !== path)
          navigate(path, { state: proposal.kind === "create" ? { tab: "source" } : undefined })
      }
      await refresh()
      await cache.invalidateQueries({ queryKey: ["adapters", org] })
    })
  const renew = (proposal: OnboardingProposal) =>
    perform(async () => {
      await api.renewOnboardingProposal(org, selected!, proposal.uuid)
      setReview(null)
      await refresh()
    })
  const dismissOutdated = () =>
    perform(async () => {
      for (const proposal of outdated)
        await api.decideOnboardingProposal(org, selected!, proposal.uuid, {
          action: "reject",
          content_hash: proposal.content_hash,
          request_id: requestId(`${proposal.uuid}:reject`),
        })
      await refresh()
    })

  const next = state?.next_step && state.next_step.adapter_uuid === bound ? state.next_step : null
  const step = next && STEPS[next.step]
  // A suggested step goes once the adapter's own setup says it is done.
  const stepDone = step?.done && adapter?.checklist?.some((item) => item.step === step.done && item.state === "done")
  const direct = state?.path === "direct"

  return (
    <>
      {(direct || state?.path === "gateway") && (
        <MessageScrollerItem messageId={`${subject.id}-path`}>
          <ActionCard
            icon={CableIcon}
            label="Next step"
            title={direct ? "Connect the device directly" : "Connect through a gateway"}
            description={
              direct
                ? "The device speaks Sparkplug B, so it needs no adapter. Add it and download its connection kit."
                : "The gateway speaks Sparkplug B for the devices behind it. Add the gateway and download its connection kit."
            }
          >
            <Button size="sm" asChild>
              <WorkLink to={`/organizations/${encodeURIComponent(org)}/devices/onboard?mode=${direct ? "direct" : "gateway"}`}>
                Open Add device
                <ArrowRightIcon data-icon="inline-end" />
              </WorkLink>
            </Button>
          </ActionCard>
        </MessageScrollerItem>
      )}
      <ProfileSections subject={subject} />
      {/* Once every drafted section is saved, the profile is published here instead of in the studio. */}
      {!active && (publishable.published || (publishable.draft && !sections.some((item) => item.status === "pending"))) && (
        <MessageScrollerItem messageId={`${subject.id}-publish`}>
          <ProfilePublishCard
            org={org}
            state={publishable}
            disabled={locked}
            onOpen={leave}
            onContinue={(text) => void send({ text })}
          />
        </MessageScrollerItem>
      )}
      {outdated.length > 1 && (
        <MessageScrollerItem messageId={`${subject.id}-outdated`}>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="text-meta text-muted-foreground">
              {outdated.length} proposals were made against an older draft.
            </p>
            <Button size="sm" variant="outline" disabled={busy || active || !canEdit} onClick={() => void dismissOutdated()}>
              Dismiss outdated proposals
            </Button>
          </div>
        </MessageScrollerItem>
      )}
      {proposals.map((proposal) => (
        <MessageScrollerItem key={proposal.uuid} messageId={proposal.uuid}>
          <AdapterProposalCard
            org={org}
            proposal={proposal}
            disabled={busy || active || !canEdit}
            blocked={blockedBy(proposal)}
            onReview={() => setReview(proposal)}
            onDecide={(action) => void decide(proposal, action)}
            onRenew={() => void renew(proposal)}
          />
        </MessageScrollerItem>
      ))}
      {waiting.length > 0 && bound && (
        <MessageScrollerItem messageId={`${subject.id}-activate`}>
          <ActionCard
            icon={PowerIcon}
            label="Ready"
            title={waiting.length === 1 ? "A device is ready to activate" : `${waiting.length} devices are ready to activate`}
            description="Activating maps every reading from the profile and starts storing them."
          >
            <div className="flex w-full flex-col divide-y">
              {waiting.slice(0, 5).map((item) => (
                <div key={item.uuid} className="flex items-center justify-between gap-2 py-1.5 first:pt-0 last:pb-0">
                  <span className="truncate font-mono text-code">{item.source_device_id}</span>
                  <Button size="sm" disabled={!canEdit} onClick={() => setActivating(item)}>
                    Activate
                  </Button>
                </div>
              ))}
            </div>
            {waiting.length > 5 && (
              <Button size="sm" variant="link" className="px-0" onClick={() => visit(adapterPath(org, bound), { tab: "devices" })}>
                See all {waiting.length} in the adapter
              </Button>
            )}
          </ActionCard>
        </MessageScrollerItem>
      )}
      {/* The card above already covers activation, so the step is not suggested twice. */}
      {next && step && !stepDone && !(next.step === "activate" && waiting.length > 0) && (
        <MessageScrollerItem messageId={`${subject.id}-next-${next.at}`}>
          <ActionCard icon={step.icon} label="Next step" title={step.label} description={next.message}>
            <Button size="sm" onClick={() => visit(adapterPath(org, next.adapter_uuid), { tab: step.tab })}>
              {step.label}
              <ArrowRightIcon data-icon="inline-end" />
            </Button>
          </ActionCard>
        </MessageScrollerItem>
      )}
      {activating && bound && (
        <ActivateAdapterDevice
          key={activating.uuid}
          org={org}
          adapter={{ uuid: bound, name: adapter?.name ?? "The adapter" }}
          candidate={activating.uuid}
          serial={activating.source_device_id}
          onClose={() => setActivating(null)}
          onActivated={(device) =>
            visit(`/organizations/${encodeURIComponent(org)}/devices/${encodeURIComponent(device.uuid)}/overview`)
          }
        />
      )}
      {review && (
        <AdapterProposalReview
          org={org}
          proposal={review}
          adapter={adapter}
          busy={busy}
          disabled={busy || active || !canEdit}
          blocked={blockedBy(review)}
          onClose={() => setReview(null)}
          onDecide={(action) => void decide(review, action)}
          onRenew={() => void renew(review)}
        />
      )}
    </>
  )
}
