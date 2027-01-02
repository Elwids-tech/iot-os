import { useState } from "react"
import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { MailIcon, UserRoundIcon, XIcon } from "lucide-react"
import { toast } from "sonner"
import type { Report, ReportRecipient, ReportRecipients } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { TextField } from "@iot-os/ui/components/form-fields"
import { SearchableSelect } from "@iot-os/ui/components/searchable-select"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { RequestError } from "../components/forms"
import { api } from "../lib/api"
import { recipientsKey } from "./requests"

const MOST = 50
const keyOf = (one: Pick<ReportRecipient, "user" | "email">) => (one.user ? `u${one.user.user_id}` : `e${one.email}`)

/** Who gets the issued editions of a report by email (FR-041). */
export function RecipientsDialog({ org, report, onClose }: { org: string; report: Pick<Report, "uuid" | "title">; onClose: () => void }) {
  const query = useQuery({ queryKey: recipientsKey(org, report.uuid), queryFn: () => api.reportRecipients(org, report.uuid), staleTime: 0, gcTime: 0 })
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="pr-6">Who gets {report.title} by email</DialogTitle>
          <DialogDescription>Members get a link to an issued edition. Each version is sent to a person once.</DialogDescription>
        </DialogHeader>
        {query.error ? (
          <RequestError error={query.error}>
            <Button variant="outline" size="sm" onClick={() => void query.refetch()}>
              Retry
            </Button>
          </RequestError>
        ) : !query.data ? (
          <Skeleton className="h-48 w-full" aria-label="Reading who gets it" />
        ) : (
          <People org={org} report={report.uuid} saved={query.data} onClose={onClose} />
        )}
      </DialogContent>
    </Dialog>
  )
}

function People({ org, report, saved, onClose }: { org: string; report: string; saved: ReportRecipients; onClose: () => void }) {
  const cache = useQueryClient()
  const [people, setPeople] = useState(saved.recipients)
  const [search, setSearch] = useState("")
  const [address, setAddress] = useState("")
  const [wrong, setWrong] = useState<string | undefined>()
  const members = useQuery({
    queryKey: ["report-share-targets", org, search.trim()],
    queryFn: () => api.reportShareTargets(org, search.trim()),
    placeholderData: keepPreviousData,
    staleTime: 30_000,
  })
  const save = useMutation({
    mutationFn: () => api.saveReportRecipients(org, report, people.map((one) => (one.user ? { user_id: one.user.user_id } : { email: one.email! }))),
    onSuccess: (now) => {
      cache.setQueryData(recipientsKey(org, report), now)
      const missed = now.recipients.filter((one) => one.user && !one.reached).map((one) => one.user!.name)
      toast.success(missed.length ? `Saved. Share the report with ${missed.join(", ")} too, or they get nothing` : "Saved who gets it")
      onClose()
    },
  })
  const taken = new Set(people.map(keyOf))
  const full = people.length >= MOST
  const found = (members.data?.users ?? []).filter((one) => !taken.has(`u${one.id}`))
  const add = () => {
    const email = address.trim().toLowerCase()
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)) return setWrong("Enter one email address.")
    if (!taken.has(`e${email}`)) setPeople([...people, { user: null, email, stopped: false, reached: true }])
    setAddress("")
    setWrong(undefined)
  }
  const changed = people.map(keyOf).join() !== saved.recipients.map(keyOf).join()
  return (
    <>
      <div className="flex min-w-0 flex-col gap-4">
        <SearchableSelect
          label="Add a member"
          value=""
          placeholder="Search members"
          disabled={full}
          options={found.map((one) => ({ value: String(one.id), label: one.name, description: one.detail ?? undefined }))}
          search={search}
          onSearchChange={setSearch}
          loading={members.isFetching}
          emptyText="No members match."
          onChange={(id) => {
            const one = found.find((member) => String(member.id) === id)
            if (one) setPeople([...people, { user: { user_id: one.id, name: one.name }, email: null, stopped: false, reached: true }])
          }}
        />
        <RequestError error={members.error} />
        {saved.outside ? (
          <form
            noValidate
            className="flex items-start gap-2"
            onSubmit={(event) => {
              event.preventDefault()
              add()
            }}
          >
            <TextField label="Add somebody without an account" type="email" className="flex-1" value={address} disabled={full} error={wrong} help="They get the PDF itself, with every figure in it." onChange={(event) => setAddress(event.target.value)} />
            <Button type="submit" variant="outline" className="mt-7" disabled={full || !address.trim()}>
              Add
            </Button>
          </form>
        ) : (
          <p className="text-body text-muted-foreground">Only members can be added. Somebody who may change the organization can allow other addresses under Settings → General.</p>
        )}
        <ul aria-label="People who get it" className="divide-y rounded-box border">
          {people.map((one) => {
            const name = one.user?.name ?? one.email!
            const why = one.stopped ? "Stopped these emails" : one.reached ? null : one.user ? "Cannot open the report, so nothing is sent. Share it with them." : "Nothing is sent: reports go to members only"
            return (
              <li key={keyOf(one)} className="flex items-center gap-3 px-3 py-2">
                {one.user ? <UserRoundIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" /> : <MailIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />}
                <span className="flex min-w-0 flex-1 flex-col">
                  <span className="truncate text-body">{name}</span>
                  {why ? <span className="text-meta text-warning">{why}</span> : !one.user && <span className="text-meta text-muted-foreground">No account, gets the PDF</span>}
                </span>
                <Button variant="ghost" size="icon-sm" aria-label={`Remove ${name}`} onClick={() => setPeople(people.filter((other) => other !== one))}>
                  <XIcon />
                </Button>
              </li>
            )
          })}
          {!people.length && <li className="px-3 py-3 text-body text-muted-foreground">Nobody yet. Issued editions are read in the portal only.</li>}
        </ul>
        {full && <p className="text-body text-muted-foreground">A report is sent to at most {MOST} people.</p>}
        <RequestError error={save.error} />
      </div>
      <DialogFooter>
        <Button variant="outline" disabled={save.isPending} onClick={onClose}>
          Cancel
        </Button>
        <Button disabled={!changed || save.isPending} onClick={() => save.mutate()}>
          {save.isPending ? "Saving…" : "Save"}
        </Button>
      </DialogFooter>
    </>
  )
}
