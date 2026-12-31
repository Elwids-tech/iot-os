import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import type { Report, ReportDelivery, ReportEdition } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import { RequestError } from "../components/forms"
import { api } from "../lib/api"
import { periodLabel, shortMomentIn } from "./model"

const WHY: Record<NonNullable<ReportDelivery["error"]>, string> = {
  cannot_open: "They cannot open the report. Share it with them, then send again.",
  emails_off: "They switched report emails off.",
  not_confirmed: "They have not confirmed their email address.",
  members_only: "Reports go to members only.",
  stopped: "They stopped these emails.",
  removed: "They were taken off the list before it was sent.",
  replaced: "A newer version was issued before it was sent.",
  refused: "The email was refused. Send again to try once more.",
}

/** Sends an issued edition, and shows what became of each email (FR-041). */
export function SendDialog({ org, report, edition, onPeople, onClose }: { org: string; report: Report; edition: ReportEdition; /** Goes to who gets it. */ onPeople: () => void; onClose: () => void }) {
  const cache = useQueryClient()
  const key = ["report-deliveries", org, report.uuid, edition.uuid]
  const query = useQuery({
    queryKey: key,
    queryFn: () => api.reportDeliveries(org, report.uuid, edition.uuid),
    staleTime: 0,
    refetchInterval: (one) => (one.state.data?.deliveries.some((each) => each.status === "queued") ? 2000 : false),
  })
  const send = useMutation({ mutationFn: () => api.sendReportEdition(org, report.uuid, edition.uuid), onSuccess: (now) => cache.setQueryData(key, now) })
  const { deliveries = [], unsent = 0 } = query.data ?? {}
  const zone = edition.timezone
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="pr-6">Send {periodLabel(edition)}</DialogTitle>
          <DialogDescription>Each person gets a version once, however often you send it.</DialogDescription>
        </DialogHeader>
        {query.error ? (
          <RequestError error={query.error}>
            <Button variant="outline" size="sm" onClick={() => void query.refetch()}>
              Retry
            </Button>
          </RequestError>
        ) : !query.data ? (
          <Skeleton className="h-32 w-full" aria-label="Reading to whom it was sent" />
        ) : (
          <div className="flex min-w-0 flex-col gap-3" aria-live="polite">
            {deliveries.length > 0 && (
              <ul aria-label="Emails" className="divide-y rounded-box border">
                {deliveries.map((one) => (
                  <li key={one.user ? one.user.user_id : one.email} className="flex flex-wrap items-center justify-between gap-x-3 px-3 py-2">
                    <span className="min-w-0 truncate text-body">{one.user?.name ?? one.email}</span>
                    <Result one={one} zone={zone} />
                    {(one.error || one.status === "uncertain") && <span className="basis-full text-meta text-muted-foreground">{one.error ? WHY[one.error] : "It was interrupted while it was sent, so it is not repeated. Ask them whether it came."}</span>}
                  </li>
                ))}
              </ul>
            )}
            <p className="text-body">
              {edition.replaced
                ? "A newer version was issued. Send that one."
                : unsent > 0
                  ? `${unsent === 1 ? "1 person has" : `${unsent} people have`} not had this version.`
                  : deliveries.length
                    ? "Everybody who gets this report has had this version, or cannot be sent it."
                    : "Nobody gets this report by email yet."}
            </p>
            <RequestError error={send.error} />
          </div>
        )}
        <DialogFooter className="sm:justify-between">
          {report.abilities.share && (
            <Button variant="outline" disabled={send.isPending} onClick={onPeople}>
              Choose who gets it…
            </Button>
          )}
          <Button className="sm:ml-auto" disabled={!unsent || edition.replaced || send.isPending} onClick={() => send.mutate()}>
            {send.isPending ? "Sending…" : unsent === 0 ? "Send" : unsent === 1 ? "Send to 1 person" : `Send to ${unsent} people`}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function Result({ one, zone }: { one: ReportDelivery; zone: string }) {
  if (one.status === "sent") return <StatusMark tone="good">Sent {shortMomentIn(one.sent_at!, zone)}</StatusMark>
  if (one.status === "queued") return <StatusMark tone="info">Being sent</StatusMark>
  if (one.status === "uncertain") return <StatusMark tone="warning">May have been sent</StatusMark>
  return <StatusMark tone="critical">Not sent</StatusMark>
}
