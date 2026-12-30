import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { Badge } from "@iot-os/ui/components/badge"
import { Button } from "@iot-os/ui/components/button"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { formatAge, formatDateTime } from "@iot-os/ui/lib/format"
import { LoadError, RequestError } from "../components/forms"
import { api } from "../lib/api"
import { periodLabel } from "./model"

const ORIGINS = { agent: "AI agent", assistant: "Assistant" }

/** What each save left, and going back to one (FR-024). The changes are saved before this opens. */
export function VersionsDialog({ org, report, revision, onRestore, onClose }: { org: string; report: string; revision: number; onRestore: (version: number) => Promise<unknown>; onClose: () => void }) {
  const query = useQuery({ queryKey: ["report", org, report, "versions", revision], queryFn: () => api.reportVersions(org, report) })
  const [going, setGoing] = useState<number | null>(null)
  const [error, setError] = useState<unknown>(null)
  return (
    <Dialog open onOpenChange={(open) => !open && going === null && onClose()}>
      <DialogContent className="flex max-h-[90dvh] flex-col sm:max-w-xl">
        <DialogHeader>
          <DialogTitle className="pr-6">Versions</DialogTitle>
          <DialogDescription>Your changes within ten minutes are one version, and each save of an AI is its own. Going back adds a version, so nothing is lost. Issued editions stay as they are.</DialogDescription>
        </DialogHeader>
        <RequestError error={error} />
        {query.error ? (
          <LoadError error={query.error} what="the versions" onRetry={query.refetch} busy={query.isFetching} />
        ) : !query.data ? (
          <Skeleton className="h-40 w-full" aria-label="Reading the versions" />
        ) : (
          <ul aria-label="Versions" tabIndex={0} className="min-h-0 divide-y overflow-y-auto rounded-box border outline-none focus-visible:ring-3 focus-visible:ring-ring/50">
            {query.data.map((one) => (
              <li key={one.revision} className="flex items-center gap-3 px-3 py-2.5">
                <div className="min-w-0 flex-1">
                  <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-body">
                    <time dateTime={one.at} className="font-medium">
                      {formatDateTime(one.at)}
                    </time>
                    <span className="text-muted-foreground">{formatAge(one.at)} ago</span>
                    {one.origin && <Badge variant="info">{ORIGINS[one.origin]}</Badge>}
                  </p>
                  <p className="text-meta wrap-anywhere text-muted-foreground">
                    {one.title}, {one.pages} {one.pages === 1 ? "page" : "pages"}
                    {one.edition && `, ${periodLabel(one.edition)}`}
                    {one.by && `. ${one.origin ? "For" : "By"} ${one.by.name}`}
                  </p>
                </div>
                {one.current ? (
                  <span className="text-body text-muted-foreground">Now</span>
                ) : (
                  <Button
                    variant="outline"
                    size="sm"
                    aria-label={`Go back to ${formatDateTime(one.at)}`}
                    disabled={going !== null}
                    onClick={() => {
                      setGoing(one.revision)
                      setError(null)
                      onRestore(one.revision).catch((reason) => {
                        setError(reason)
                        setGoing(null)
                      })
                    }}
                  >
                    {going === one.revision ? "Going back…" : "Go back"}
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
      </DialogContent>
    </Dialog>
  )
}
