import { useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import type { AssistantProposal, AssistantSubject } from "@iot-os/api-client"
import { ActionCard } from "@iot-os/ui/components/action-card"
import { Badge } from "@iot-os/ui/components/badge"
import { Button } from "@iot-os/ui/components/button"
import { MessageScrollerItem } from "@iot-os/ui/components/message-scroller"
import { FilePenLineIcon } from "lucide-react"
import { toast } from "sonner"
import { api } from "../../lib/api"
import { useDirtyContext } from "../../lib/unsaved"
import { ProposalReview } from "../ProposalReview"
import { useAssistant } from "../session"
import { draftProposals } from "../work"
import { sectionLabel } from "./Decided"

/** The profile sections that wait for the person's review, for a profile or for the device being set up. */
export function ProfileSections({ subject }: { subject: AssistantSubject }) {
  const { org, selected, detail, active, busy, refresh, requestId } = useAssistant()
  const cache = useQueryClient()
  const { dirty } = useDirtyContext()
  const [review, setReview] = useState<AssistantProposal | null>(null)
  const pending = draftProposals(detail).filter((item) => item.status === "pending" && item.subject_id === subject.id)

  async function decide(proposal: AssistantProposal, decision: "approve" | "reject") {
    if (!selected) return
    if (decision === "approve" && dirty) throw new Error("Save or discard your edits on the page before saving this section.")
    const result = await api.assistantDecision(org, selected, proposal.id, {
      decision,
      content_hash: proposal.content_hash,
      request_id: requestId(`${proposal.id}:${decision}`),
    })
    if (result.result) {
      toast.success(`Saved ${proposal.section} to draft ${result.result.draft_revision}`)
      const refetchType = dirty ? "none" : "active"
      await cache.invalidateQueries({ queryKey: ["profiles", org], refetchType })
      await cache.invalidateQueries({ queryKey: ["profile", org, result.result.profile_uuid], refetchType })
    }
    if (result.notice) toast.info(result.notice)
    await refresh()
  }

  return (
    <>
      {pending.map((proposal) => (
        <MessageScrollerItem key={proposal.id} messageId={proposal.id}>
          <ActionCard
            icon={FilePenLineIcon}
            label={subject.kind === "onboarding" ? "Device type proposal" : "Profile proposal"}
            title={sectionLabel(proposal.section)}
            description={proposal.summary}
          >
            <Badge variant="outline">
              {proposal.changes.length} {proposal.changes.length === 1 ? "change" : "changes"}
            </Badge>
            <Button size="sm" disabled={busy || active} onClick={() => setReview(proposal)}>
              Review section
            </Button>
          </ActionCard>
        </MessageScrollerItem>
      ))}
      {review && selected && (
        <ProposalReview
          key={review.id}
          org={org}
          conversation={selected}
          proposal={review}
          sources={detail?.sources ?? []}
          dirty={dirty}
          busy={active}
          onClose={() => setReview(null)}
          onPreview={(next) => {
            setReview(next)
            void refresh()
          }}
          onDecision={decide}
        />
      )}
    </>
  )
}
