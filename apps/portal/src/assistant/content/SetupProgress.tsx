import type { AssistantSubject } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { Status } from "@iot-os/ui/components/status-mark"
import { ExternalLinkIcon } from "lucide-react"
import { setupSteps, stepState, StepMark } from "../../adapters/SetupSteps"
import { checklistStep } from "../../adapters/source"
import { useAssistant } from "../session"
import { adapterPath, useSubjectAdapter } from "./OnboardingWork"
import { WorkLink } from "./WorkLink"

/** The adapter's own setup steps beside its conversation, from the same checklist its page shows. */
export function SetupProgress({ subject }: { subject: AssistantSubject }) {
  const { org, visit } = useAssistant()
  const uuid = subject.target!.uuid
  const adapter = useSubjectAdapter(org, uuid, true)
  if (!adapter) return <Skeleton className="m-4 h-60" />
  const path = adapterPath(org, uuid)
  const checklist = adapter.checklist ?? []
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto p-4">
      <div className="flex flex-col gap-0.5">
        <h2 className="text-heading">{adapter.name}</h2>
        <p className="text-meta text-muted-foreground">
          {adapter.applied_revision_uuid ? "Deployed" : "Adapter draft"} · revision {adapter.draft_revision}
        </p>
      </div>
      <ol className="flex flex-col gap-4">
        {setupSteps.map((step, index) => (
          <li key={step.tab} className="flex gap-3">
            <StepMark number={index + 1} state={stepState(checklist, step.items)} />
            <div className="flex min-w-0 flex-1 flex-col gap-2">
              <h3 className="text-body font-medium">
                {step.tab === "decoder" && adapter.source.type === "opcua" ? "Review" : step.label}
              </h3>
              <ul className="flex flex-col gap-2">
                {checklist
                  .filter((item) => step.items.includes(item.step))
                  .map((item) => {
                    const place = checklistStep(item.step, adapter.source.type)
                    return (
                      <li key={item.step} className="flex flex-col items-start gap-0.5 text-meta">
                        <Button
                          variant="link"
                          size="sm"
                          className="link-target h-auto p-0 text-foreground"
                          onClick={() => visit(path, { tab: place.tab })}
                        >
                          {place.label}
                        </Button>
                        <Status value={item.state} domain="checklist" />
                        {item.detail && <span className="text-meta text-muted-foreground">{item.detail}</span>}
                      </li>
                    )
                  })}
              </ul>
            </div>
          </li>
        ))}
      </ol>
      <div className="mt-auto flex flex-col gap-2 border-t pt-4">
        <Button variant="outline" size="sm" asChild>
          <WorkLink to={path}>
            <ExternalLinkIcon data-icon="inline-start" />
            Open the adapter page
          </WorkLink>
        </Button>
        <p className="text-meta text-muted-foreground">The same steps as on the adapter’s own page. Do any of them there, or here.</p>
      </div>
    </div>
  )
}

/** The same steps in one line, where there is no room beside the conversation. */
export function SetupLine({ subject }: { subject: AssistantSubject }) {
  const { org, visit } = useAssistant()
  const uuid = subject.target!.uuid
  const adapter = useSubjectAdapter(org, uuid, true)
  const checklist = adapter?.checklist ?? []
  const next = checklist.find((item) => item.state !== "done")
  if (!adapter || !next) return null
  const place = checklistStep(next.step, adapter.source.type)
  const done = checklist.filter((item) => item.state === "done").length
  return (
    <span className="flex flex-wrap items-center gap-x-2">
      Setup {done} of {checklist.length} · Next:
      <Button
        variant="link"
        size="sm"
        className="link-target h-auto p-0 text-meta"
        onClick={() => visit(adapterPath(org, uuid), { tab: place.tab })}
      >
        {place.label}
      </Button>
    </span>
  )
}
