import type { AssistantDetail, OnboardingProposal } from "@iot-os/api-client"
import { Marker, MarkerContent } from "@iot-os/ui/components/marker"
import { CheckIcon } from "lucide-react"
import { draftProposals } from "../work"

const SECTION_LABELS: Record<string, string> = {
  identity: "Name and code",
  parameters: "Readings",
  groups: "Reading groups",
  calculations: "Calculated readings",
}
/** A profile section in the words people use. */
export const sectionLabel = (section: string) => SECTION_LABELS[section] ?? section

/** One line for something that was decided or done, where it happened in the conversation. */
export function Decided({ text, applied }: { text: string; applied: boolean }) {
  return (
    <Marker>
      <MarkerContent>
        <span className="flex items-center gap-2">
          {applied && <CheckIcon className="size-4" />}
          {text}
        </span>
      </MarkerContent>
    </Marker>
  )
}

function adapterDecision(proposal: OnboardingProposal) {
  const name = proposal.adapter_name ?? proposal.name ?? "the adapter"
  if (proposal.status === "rejected")
    return proposal.kind === "change" ? "Dismissed a change to the draft" : `Dismissed: ${name}`
  if (proposal.kind === "reuse") return `Using the adapter ${name}`
  return proposal.kind === "create" ? `Created the draft adapter ${name}` : "Applied a change to the adapter draft"
}

/** What was decided in the conversation, and the fetches it ran, to show among its messages. */
export function decisions(detail: AssistantDetail) {
  const items: { id: string; at: string | null | undefined; text: string; applied: boolean }[] = []
  for (const proposal of detail.adapter_proposals ?? [])
    if (proposal.status !== "pending")
      items.push({ id: proposal.uuid, at: proposal.created_at, text: adapterDecision(proposal), applied: proposal.status === "applied" })
  for (const proposal of draftProposals(detail))
    if (proposal.status === "applied" && proposal.result)
      items.push({
        id: proposal.id,
        at: proposal.created_at,
        text: `Saved ${proposal.section} · draft ${proposal.result.draft_revision}`,
        applied: true,
      })
  for (const subject of detail.subjects) {
    const fetched = subject.state?.last_fetch
    if (fetched && subject.target?.uuid === fetched.adapter_uuid)
      items.push({
        id: `fetch-${fetched.at}`,
        at: fetched.at,
        text: fetched.error
          ? `Fetch now failed: ${fetched.error}`
          : `Ran Fetch now: HTTP ${fetched.status}, ${fetched.record_count} records. The stored cursor did not move.`,
        applied: !fetched.error,
      })
  }
  return items
}
