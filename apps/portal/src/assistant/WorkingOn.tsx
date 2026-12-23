import { useLocation } from "react-router-dom"
import { FilePenLineIcon, PlugIcon, RadioTowerIcon, WorkflowIcon, type LucideIcon } from "lucide-react"
import { SOURCE_LABELS } from "./content/AdapterProposal"
import { SetupLine } from "./content/SetupProgress"
import { WorkLink } from "./content/WorkLink"
import { useAssistant } from "./session"
import { kindLabels, latestSubject } from "./work"

function Place({ to, icon: Icon, name, children }: { to: string; icon: LucideIcon; name: string; children: string }) {
  // On the item's own page a link to it would go nowhere.
  const here = useLocation().pathname.startsWith(to)
  const content = (
    <>
      <Icon className="size-3.5 shrink-0" />
      <span className="truncate">{here ? name : children}</span>
    </>
  )
  return here ? (
    <span className="flex min-w-0 items-center gap-1">{content}</span>
  ) : (
    <WorkLink className="flex min-w-0 items-center gap-1 text-primary hover:underline" to={to}>
      {content}
    </WorkLink>
  )
}

/** What the conversation is working on, with the way to it. */
export function WorkingOn({ steps = true }: { steps?: boolean }) {
  const { org, detail } = useAssistant()
  const subject = latestSubject(detail)
  if (!detail || !subject || subject.kind === "general") return null
  const at = (section: string) => `/organizations/${encodeURIComponent(org)}/${section}`
  const target = subject.target
  const profile = detail.profile_uuid && {
    path: at(`device-profiles/${encodeURIComponent(detail.profile_uuid)}`),
    name: detail.profile_name ?? "the profile draft",
  }
  const gone = subject.removed ? "was deleted" : !subject.allowed ? "is no longer open to you" : null
  if (!gone && !target && !profile && !subject.state?.source_type) return null
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-meta text-muted-foreground">
      {gone && <span>What this was about ({kindLabels[subject.kind].toLowerCase()}) {gone}. Ask about something else to go on.</span>}
      {subject.kind === "onboarding" && target && (
        <Place to={at(`device-adapters/${encodeURIComponent(target.uuid)}`)} icon={PlugIcon} name={target.name}>
          {`Open ${target.name}`}
        </Place>
      )}
      {subject.kind === "automation" && target && (
        <Place to={at(`automation/${encodeURIComponent(target.uuid)}`)} icon={WorkflowIcon} name={target.name}>
          {`Open ${target.name}`}
        </Place>
      )}
      {subject.state?.path === "adapter" && subject.state.source_type && (
        <span className="flex items-center gap-1">
          <RadioTowerIcon className="size-3.5 shrink-0" />
          {SOURCE_LABELS[subject.state.source_type]}
        </span>
      )}
      {!gone && profile && (
        <Place to={`${profile.path}/review`} icon={FilePenLineIcon} name={profile.name}>
          {`Publish ${profile.name}`}
        </Place>
      )}
      {steps && !gone && subject.kind === "onboarding" && target && <SetupLine subject={subject} />}
    </div>
  )
}
