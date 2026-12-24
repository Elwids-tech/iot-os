import { Suspense, useState } from "react"
import { Button } from "@iot-os/ui/components/button"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { Maximize2Icon, XIcon } from "lucide-react"
import { DraftDecision, DraftDialog, DraftGrid } from "./content/DashboardDraft"
import { audienceInWords, type DashboardDraft } from "./content/draftWords"
import { useAssistant } from "./session"

/** The draft that waits, beside the conversation that changes it (spec 045 US5). */
export function DraftBeside({ draft, onClose }: { draft: DashboardDraft; onClose: () => void }) {
  const { organizationName } = useAssistant()
  const [large, setLarge] = useState(false)
  return (
    <>
      <div className="flex flex-col gap-2 border-b px-4 py-2">
        <div className="flex items-start gap-1">
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <h2 className="truncate text-heading">{draft.changes.dashboard.name}</h2>
            <p className="text-meta text-muted-foreground">Draft, not saved yet. {audienceInWords(draft.changes, organizationName)}</p>
          </div>
          <Button variant="ghost" size="icon-sm" aria-label="Full-size preview" title="Full-size preview" onClick={() => setLarge(true)}>
            <Maximize2Icon />
          </Button>
          <Button variant="ghost" size="icon-sm" aria-label="Close the draft" title="Close the draft" onClick={onClose}>
            <XIcon />
          </Button>
        </div>
        <DraftDecision draft={draft} />
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto p-3">
        <Suspense fallback={<Skeleton className="h-64" />}>
          <DraftGrid change={draft.changes} />
        </Suspense>
      </div>
      {large && <DraftDialog draft={draft} onClose={() => setLarge(false)} />}
    </>
  )
}
