import { useEffect } from "react"
import { useLocation, useNavigate } from "react-router-dom"
import type { AssistantProposal, AssistantSubject } from "@iot-os/api-client"
import type { Workflow } from "@iot-os/workflow-editor"
import { ActionCard } from "@iot-os/ui/components/action-card"
import { Alert, AlertDescription } from "@iot-os/ui/components/alert"
import { Badge } from "@iot-os/ui/components/badge"
import { Button } from "@iot-os/ui/components/button"
import { MessageScrollerItem } from "@iot-os/ui/components/message-scroller"
import { WorkflowIcon } from "lucide-react"
import { toast } from "sonner"
import { changedNodes } from "../../automation/assistant-draft"
import { DeviceStateReview } from "../../automation/DeviceStateConfig"
import { useAssistant, useAssistantActions, useOpenEditor } from "../session"
import { blankWorkflow, draftMoved, draftProposals, type AutomationTarget } from "../work"

const added = "Proposal added to the draft. Review the canvas, then save when ready"
/** The graph of an automation proposal. */
const graphOf = (proposal: AssistantProposal) => proposal.changes[0]?.values.workflow as unknown as Workflow | undefined
const targetOf = (proposal: AssistantProposal) => proposal.before as unknown as AutomationTarget

/** The editor on the page, when it holds the automation the subject is about. */
function useMatchingEditor(subject: AssistantSubject, before: AutomationTarget) {
  const editor = useOpenEditor()
  if (!editor) return null
  if (subject.target) return subject.target.uuid === editor.uuid ? editor : null
  // Not saved when it was asked for; the editor may have saved it since.
  return !editor.uuid || !draftMoved(before, editor) ? editor : null
}

/** A proposed automation. Using it changes only the open editor's draft, which Undo takes back. */
export function AutomationProposal({ subject }: { subject: AssistantSubject }) {
  const { org, detail, active, busy, used, markUsed, leave, visit } = useAssistant()
  const proposal = draftProposals(detail).findLast((item) => item.status === "pending" && item.subject_id === subject.id)
  const editor = useMatchingEditor(subject, proposal && targetOf(proposal))
  const graph = proposal && graphOf(proposal)
  if (!proposal || !graph) return null
  const taken = used.includes(proposal.id)
  const moved = editor ? draftMoved(targetOf(proposal), editor) : false
  const labelOf = (type: string) => editor?.registry.find((item) => item.type === type)?.label ?? type
  return (
    <MessageScrollerItem messageId={proposal.id}>
      <ActionCard
        icon={WorkflowIcon}
        label="Workflow proposal"
        title="Review the proposed workflow"
        description={proposal.summary}
      >
        <div className="flex w-full flex-col gap-3">
          <Badge variant="outline">
            Validated draft · {graph.nodes.length} nodes · {graph.edges.length} connections
          </Badge>
          <ul className="flex flex-col gap-2 text-sm">
            {changedNodes(targetOf(proposal)?.workflow ?? blankWorkflow, graph).map(({ node, change }) => (
              <li key={node.id}>
                {change} {labelOf(node.type)} · {node.id}
              </li>
            ))}
          </ul>
          {graph.nodes
            .filter((node) => node.type === "action.command.v1")
            .map((node) => (
              <DeviceStateReview key={node.id} org={org} node={node} graph={graph} />
            ))}
          <details>
            <summary className="cursor-pointer text-sm">Full proposed configuration</summary>
            <pre className="max-h-64 overflow-auto text-xs">{JSON.stringify(graph, null, 2)}</pre>
          </details>
          <p className="text-sm text-muted-foreground">
            Using this proposal updates your editable draft. Save and review activation when ready. Undo restores the
            previous graph.
          </p>
          {moved && !taken && (
            <Alert>
              <AlertDescription>
                Your draft changed after this request. Ask for an updated proposal to preserve your edits.
              </AlertDescription>
            </Alert>
          )}
        </div>
        {editor || taken ? (
          <Button
            size="sm"
            disabled={busy || active || taken || moved || editor?.disabled}
            onClick={() => {
              if (!editor || draftMoved(targetOf(proposal), editor)) return
              editor.apply(graph)
              markUsed(proposal.id)
              leave()
              toast.success(added)
            }}
          >
            {taken ? "Added to draft" : "Use this draft"}
          </Button>
        ) : (
          <Button
            size="sm"
            disabled={busy || active}
            onClick={() =>
              visit(`/organizations/${encodeURIComponent(org)}/automation/${encodeURIComponent(subject.target?.uuid ?? "new")}`, {
                proposal: { id: proposal.id, before: targetOf(proposal), graph },
              })
            }
          >
            Open in the editor
          </Button>
        )}
      </ActionCard>
    </MessageScrollerItem>
  )
}

type Carried = { id: string; before: AutomationTarget; graph: Workflow }

/** Puts a proposal opened from elsewhere on the canvas, once its editor has loaded, unless the draft moved on. */
export function CarriedProposal() {
  const { markUsed } = useAssistantActions()
  const editor = useOpenEditor()
  const location = useLocation()
  const navigate = useNavigate()
  const carried = (location.state as { proposal?: Carried } | null)?.proposal
  const ready = !!editor && !editor.disabled
  useEffect(() => {
    if (!carried || !editor || editor.disabled) return
    // Taken once: going back to this page later opens it as it is saved.
    navigate(location.pathname + location.search, { replace: true, state: null })
    if (draftMoved(carried.before, editor)) {
      toast.info("The automation changed after this proposal. Ask for an updated one to keep both.")
      return
    }
    editor.apply(carried.graph)
    markUsed(carried.id)
    toast.success(added)
  }, [carried?.id, ready])
  return null
}
