import { useEffect, useState, type ReactNode } from "react"
import { keepPreviousData, useMutation, useQuery } from "@tanstack/react-query"
import { toast } from "sonner"
import { LinkIcon, UserRoundIcon, UsersRoundIcon, XIcon } from "lucide-react"
import type { DashboardAccessInput, DashboardAccessLevel, DashboardAccessSettings, DashboardShare, DashboardShareTarget } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { ChoiceCard } from "@iot-os/ui/components/choice-card"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@iot-os/ui/components/dialog"
import { FieldLegend, FieldSet } from "@iot-os/ui/components/field"
import { RadioGroup } from "@iot-os/ui/components/radio-group"
import { SearchableSelect } from "@iot-os/ui/components/searchable-select"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@iot-os/ui/components/select"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { RequestError } from "./forms"

const key = (share: Pick<DashboardShare, "type" | "id">) => `${share.type}:${share.id}`

// The marks are the dashboards' tour's, which is the only one that comes here.

/**
 * Who can open and edit one thing its author made, a dashboard or a report. The owner and
 * people who manage such things always have full access; shares add view or edit for members
 * and roles, and limit who can open it when access is restricted.
 */
export function SharingDialog({
  noun,
  name,
  description,
  everyone,
  hidden,
  children,
  settingsKey,
  targetsKey,
  read,
  write,
  find,
  access: given,
  link,
  onClose,
  onSaved,
}: {
  noun: "dashboard" | "report"
  name: string
  description: string
  /** What it means to let the whole organization in. */
  everyone: { title: string; description: string }
  /** What it means for others when it is restricted. */
  hidden: string
  /** What the person should know before they share it. */
  children?: ReactNode
  settingsKey: readonly unknown[]
  targetsKey: readonly unknown[]
  read: () => Promise<DashboardAccessSettings>
  write: (values: DashboardAccessInput) => Promise<DashboardAccessSettings>
  find: (search: string) => Promise<{ roles: DashboardShareTarget[]; users: DashboardShareTarget[] }>
  /** What is known of it before it is read. */
  access: DashboardAccessLevel
  link: string
  onClose: () => void
  onSaved: (settings: DashboardAccessSettings) => void
}) {
  const settings = useQuery({
    queryKey: settingsKey,
    queryFn: read,
    staleTime: 0,
  })
  const [access, setAccess] = useState<DashboardAccessLevel>(given)
  const [shares, setShares] = useState<DashboardShare[]>([])
  const [search, setSearch] = useState("")
  const [dirty, setDirty] = useState(false)
  useEffect(() => {
    if (!settings.data || dirty) return
    setAccess(settings.data.access)
    setShares(settings.data.shares)
  }, [settings.data])
  const targets = useQuery({
    queryKey: [...targetsKey, search.trim()],
    queryFn: () => find(search.trim()),
    placeholderData: keepPreviousData,
    staleTime: 30000,
  })
  const save = useMutation({
    mutationFn: () => write({ access, shares: shares.map(({ type, id, level }) => ({ type, id, level })) }),
    onSuccess: (next) => {
      onSaved(next)
      toast.success("Sharing updated")
      onClose()
    },
  })
  const owner = settings.data?.owner
  const taken = new Set(shares.map(key))
  const available = [...(targets.data?.roles ?? []), ...(targets.data?.users ?? [])].filter(
    (target) => !taken.has(key(target)) && !(target.type === "user" && target.id === owner?.id),
  )
  const change = (next: DashboardShare[]) => {
    setShares(next)
    setDirty(true)
  }
  async function copyLink() {
    try {
      await navigator.clipboard.writeText(link)
      toast.success(`${noun === "report" ? "Report" : "Dashboard"} link copied`)
    } catch {
      toast.error("The browser blocked copying. Copy the address bar instead")
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && !save.isPending && onClose()}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>Share {name}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        {settings.isPending ? (
          <Skeleton className="h-64 w-full" />
        ) : settings.error ? (
          <RequestError error={settings.error}>
            <Button variant="outline" size="sm" onClick={() => settings.refetch()}>
              Retry
            </Button>
          </RequestError>
        ) : (
          <div className="flex min-w-0 flex-col gap-5">
            <FieldSet data-guide="dashboard.share.access">
              <FieldLegend variant="label">Who can open it</FieldLegend>
              <RadioGroup
                value={access}
                onValueChange={(value) => {
                  setAccess(value as DashboardAccessLevel)
                  setDirty(true)
                }}
                className="gap-2"
              >
                <ChoiceCard
                  value="organization"
                  title={everyone.title}
                  description={everyone.description}
                />
                <ChoiceCard
                  value="restricted"
                  title="Only the people and roles below"
                  description={hidden}
                />
              </RadioGroup>
            </FieldSet>

            <div data-guide="dashboard.share.people" className="flex flex-col gap-2">
              <SearchableSelect
                label="Add people or roles"
                value=""
                placeholder="Search members and roles"
                options={available.map((target) => ({
                  value: key(target),
                  label: `${target.name}${target.detail ? ` · ${target.detail}` : ""}`,
                }))}
                search={search}
                onSearchChange={setSearch}
                loading={targets.isFetching}
                emptyText="No members or roles match."
                onChange={(value) => {
                  const target = available.find((item) => key(item) === value)
                  if (target) change([...shares, { ...target, level: "view" }])
                }}
              />
              <RequestError error={targets.error} />
            </div>

            <ul aria-label="People and roles with access" className="divide-y rounded-box border">
              {owner && (
                <li className="flex items-center gap-3 px-3 py-2">
                  <UserRoundIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
                  <span className="min-w-0 flex-1 truncate text-body">{owner.name ?? "Former member"}</span>
                  <span className="text-meta text-muted-foreground">Owner</span>
                </li>
              )}
              {shares.map((share) => (
                <li key={key(share)} className="flex items-center gap-3 px-3 py-2">
                  {share.type === "role" ? (
                    <UsersRoundIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
                  ) : (
                    <UserRoundIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
                  )}
                  <span className="flex min-w-0 flex-1 flex-col">
                    <span className="truncate text-body">{share.name}</span>
                    {share.detail && <span className="truncate text-meta text-muted-foreground">{share.detail}</span>}
                  </span>
                  <Select
                    value={share.level}
                    onValueChange={(level) =>
                      change(shares.map((item) => (key(item) === key(share) ? { ...item, level: level as DashboardShare["level"] } : item)))
                    }
                  >
                    <SelectTrigger size="sm" className="w-28" aria-label={`Access for ${share.name}`}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent align="end">
                      <SelectItem value="view">Can view</SelectItem>
                      <SelectItem value="edit">Can edit</SelectItem>
                    </SelectContent>
                  </Select>
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    aria-label={`Remove ${share.name}`}
                    onClick={() => change(shares.filter((item) => key(item) !== key(share)))}
                  >
                    <XIcon />
                  </Button>
                </li>
              ))}
              {!shares.length && (
                <li className="px-3 py-3 text-meta text-muted-foreground">
                  {access === "restricted"
                    ? `Only the owner and ${noun} managers can open it. Add people or roles to share it.`
                    : "Add people or roles to let them edit it, too."}
                </li>
              )}
            </ul>
            {children}
            <RequestError error={save.error} />
          </div>
        )}
        <DialogFooter className="sm:justify-between">
          <Button variant="outline" onClick={() => void copyLink()}>
            <LinkIcon data-icon="inline-start" />
            Copy link
          </Button>
          <div className="flex flex-col-reverse gap-2 sm:flex-row">
            <Button variant="outline" disabled={save.isPending} onClick={onClose}>
              Cancel
            </Button>
            <Button data-guide="dashboard.share.save" disabled={!dirty || save.isPending || !settings.data} onClick={() => save.mutate()}>
              {save.isPending ? "Saving…" : "Save sharing"}
            </Button>
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
