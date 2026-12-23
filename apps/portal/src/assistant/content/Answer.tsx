import type { AssistantRun, AssistantView } from "@iot-os/api-client"
import { Alert, AlertDescription } from "@iot-os/ui/components/alert"
import { Bubble, BubbleContent } from "@iot-os/ui/components/bubble"
import { Button } from "@iot-os/ui/components/button"
import { Markdown, MarkdownLink } from "@iot-os/ui/components/markdown"
import { evidenceMarkdown, type EvidenceTarget } from "../../automation/execution-evidence"
import { usePanel } from "../../panel/context"
import { useAssistant, useOpenEditor } from "../session"
import { Views } from "../views/Views"
import { Used } from "./Used"

/**
 * A reply, with its charts and tables and what it read: the guides it cites, or the
 * recorded run it explains.
 */
export function Answer({ run, views }: { run: AssistantRun; views?: AssistantView[] }) {
  const { setGuide } = usePanel()
  return (
    <>
      {run.answer && (
        <Bubble variant="ghost">
          <BubbleContent>
            {run.execution ? <Explained run={run} /> : <Markdown>{run.answer}</Markdown>}
          </BubbleContent>
        </Bubble>
      )}
      {run.unconfirmed && run.unconfirmed.length > 0 && (
        <p role="note" className="text-meta text-warning">
          Not found in the stored readings: {run.unconfirmed.join(", ")}. Check {run.unconfirmed.length === 1 ? "it" : "them"} before relying on{" "}
          {run.unconfirmed.length === 1 ? "it" : "them"}.
        </p>
      )}
      <Views views={views} />
      {run.help_answer?.citations.map((citation) => (
        <Button
          key={citation.citation_id}
          variant="link"
          className="h-auto justify-start whitespace-normal px-0 text-left"
          onClick={() => setGuide({ slug: citation.slug, heading: citation.heading })}
        >
          {citation.title} · {citation.heading_title}
        </Button>
      ))}
      {run.execution && <Execution run={run} />}
      <Used run={run} />
    </>
  )
}

/** Shows a step or action of the recorded run, in its editor when that is open. */
function useEvidence(run: AssistantRun) {
  const { org, leave, visit } = useAssistant()
  const editor = useOpenEditor()
  return (target: EvidenceTarget) => {
    if (editor?.uuid && editor.uuid === run.execution?.workflow_uuid) {
      editor.showEvidence(target)
      leave()
    } else if (run.execution)
      visit(`/organizations/${encodeURIComponent(org)}/automation/${encodeURIComponent(run.execution.workflow_uuid)}`, {
        evidence: target,
      })
  }
}

/** The answer's references to recorded evidence, as buttons that open it. */
function Explained({ run }: { run: AssistantRun }) {
  const show = useEvidence(run)
  const { markdown, targets } = evidenceMarkdown(run.answer ?? "", run.execution)
  return (
    <Markdown
      components={{
        a: (props) => {
          const target = props.href?.startsWith("#evidence-")
            ? targets[Number(props.href.slice("#evidence-".length))]
            : undefined
          return target ? (
            <Button
              variant="outline"
              size="sm"
              className="h-auto whitespace-normal px-1 py-0 align-baseline"
              onClick={() => show(target)}
            >
              {props.children}
            </Button>
          ) : (
            <MarkdownLink {...props} />
          )
        },
      }}
    >
      {markdown}
    </Markdown>
  )
}

function Execution({ run }: { run: AssistantRun }) {
  const show = useEvidence(run)
  const execution = run.execution!
  return (
    <div className="flex flex-col items-start gap-1">
      <Button variant="outline" size="sm" className="h-auto min-h-7 whitespace-normal text-left" onClick={() => show({ evaluationId: execution.evaluation_id })}>
        View evaluation {execution.evaluation_id} · deployment {execution.generation} · draft {execution.draft_revision}
      </Button>
      <p className="text-meta text-muted-foreground">
        Evidence captured {new Date(execution.captured_at).toLocaleString()}. Delivery may have progressed since this
        response.
      </p>
      {execution.trace_truncated && (
        <Alert>
          <AlertDescription>
            This execution has a partial trace. The explanation can only cover retained evidence.
          </AlertDescription>
        </Alert>
      )}
    </div>
  )
}
