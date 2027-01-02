import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { BellOffIcon, ChevronDownIcon } from "lucide-react"
import { Link } from "react-router-dom"
import { toast } from "sonner"
import type { ConnectivityMute, MuteTargetType } from "@iot-os/api-client"
import { Alert, AlertDescription, AlertTitle } from "@iot-os/ui/components/alert"
import { Button } from "@iot-os/ui/components/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@iot-os/ui/components/collapsible"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { DurationPicker } from "@iot-os/ui/components/duration-picker"
import { Field, FieldGroup, FieldLabel } from "@iot-os/ui/components/field"
import { TextareaField, TextField } from "@iot-os/ui/components/form-fields"
import { Panel } from "@iot-os/ui/components/panel"
import { useNow } from "@iot-os/ui/hooks/use-now"
import { errorMessage, fieldError, RequestError } from "../components/forms"
import { devicePath, gatewayPath, profilePath } from "../devices/shared"
import { hierarchyPath } from "../hierarchy/shared"
import { api } from "../lib/api"
import { clientId } from "../lib/client-id"
import { longestMute, muteCovers, muteLengths, muteWhy, untilText } from "./model"

export type MuteTarget = { type: MuteTargetType; uuid: string; name: string }

const MUTES = "connectivity-mutes"

/** The active mutes: every one, or those set on one thing itself. */
export function useConnectivityMutes(org: string, target?: Pick<MuteTarget, "type" | "uuid">, enabled = true) {
  return useQuery({
    queryKey: [MUTES, org, target?.type ?? "all", target?.uuid ?? ""],
    queryFn: ({ signal }) => api.connectivityMutes(org, target, signal),
    enabled,
    refetchInterval: 60_000,
  })
}

/** A mute changes what every list of alerts and every device page shows. */
function useForgetMutes(org: string) {
  const cache = useQueryClient()
  return () =>
    Promise.all(
      [MUTES, "device-connectivity", "alerts", "alert"].map((key) => cache.invalidateQueries({ queryKey: [key, org] })),
    )
}

const targetPath = (org: string, { type, uuid }: ConnectivityMute["target"]) =>
  uuid === null
    ? null
    : type === "device"
      ? `${devicePath(org, uuid)}/connectivity`
      : type === "gateway"
        ? gatewayPath(org, uuid)
        : type === "place"
          ? hierarchyPath(org, uuid)
          : `${profilePath(org, uuid)}/offline-alerts`

function TargetName({ org, target }: { org: string; target: ConnectivityMute["target"] }) {
  const path = targetPath(org, target)
  const name = target.name ?? "Something deleted"
  return path ? (
    <Link className="underline underline-offset-4 link-target" to={path}>
      {name}
    </Link>
  ) : (
    <>{name}</>
  )
}

function EndMute({ org, mute }: { org: string; mute: ConnectivityMute }) {
  const forget = useForgetMutes(org)
  const end = useMutation({
    mutationFn: () => api.endConnectivityMute(org, mute.uuid),
    onSuccess: async () => {
      toast.success("Mute ended. Anything still offline now shows under Alerts.")
      await forget()
    },
    onError: (error) => toast.error(errorMessage(error)),
  })
  return (
    <Button
      size="sm"
      variant="outline"
      className="text-foreground"
      disabled={end.isPending}
      aria-label={`End the mute of ${mute.target.name ?? "something deleted"}`}
      onClick={() => end.mutate()}
    >
      {end.isPending ? "Ending…" : "End mute"}
    </Button>
  )
}

/** Says on a page that its offline alerts are muted: until when, by whom and why. */
export function MuteNotice({
  org,
  mute,
  here,
  canManage,
}: {
  org: string
  mute: ConnectivityMute
  /** The page's own thing; a mute of anything else names it, and is ended there. */
  here: Pick<MuteTarget, "type" | "uuid">
  canManage: boolean
}) {
  useNow()
  if (Date.parse(mute.until) <= Date.now()) return null
  const own = mute.target.type === here.type && mute.target.uuid === here.uuid
  const why = muteWhy(mute)
  return (
    <Alert>
      <BellOffIcon />
      <AlertTitle>Offline alerts muted until {untilText(mute.until)}</AlertTitle>
      <AlertDescription className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <span className="min-w-0 break-words">
          {!own && (
            <>
              Muted with <TargetName org={org} target={mute.target} />
              {why && ". "}
            </>
          )}
          {why}
        </span>
        {own && canManage && <EndMute org={org} mute={mute} />}
      </AlertDescription>
    </Alert>
  )
}

/** The notice of a gateway, place or profile, which asks for its own mutes. */
export function TargetMuteNotice({ org, target, canManage }: { org: string; target: MuteTarget; canManage: boolean }) {
  // The one that lasts longest: an earlier end changes nothing for it.
  const mute = useConnectivityMutes(org, target).data?.at(-1)
  return mute ? <MuteNotice org={org} mute={mute} here={target} canManage={canManage} /> : null
}

/** Local time as a datetime-local input writes it. */
const localTime = (at: number) => new Date(at - new Date(at).getTimezoneOffset() * 60_000).toISOString().slice(0, 16)

/** Mutes offline alerts of one thing until a time (FR-027). */
export function MuteDialog({ org, target, onClose }: { org: string; target: MuteTarget; onClose: () => void }) {
  const [length, setLength] = useState("3600")
  const [until, setUntil] = useState(() => localTime(Date.now() + 2 * 86400_000))
  const [reason, setReason] = useState("")
  // One id for every try, so a retry after a lost answer makes no second mute.
  const [uuid] = useState(clientId)
  const forget = useForgetMutes(org)
  const mute = useMutation({
    mutationFn: () =>
      api.muteConnectivity(org, {
        uuid,
        target_type: target.type,
        target_uuid: target.uuid,
        until: (length === "until" ? new Date(until) : new Date(Date.now() + Number(length) * 1000)).toISOString(),
        reason: reason.trim() || null,
      }),
    onSuccess: async (made) => {
      toast.success(`Offline alerts muted until ${untilText(made.until)}.`)
      onClose()
      await forget()
    },
  })
  const untilError = fieldError(mute.error, "until")
  const reasonError = fieldError(mute.error, "reason")
  return (
    <Dialog open onOpenChange={(open) => !open && !mute.isPending && onClose()}>
      <DialogContent>
        <form
          className="flex flex-col gap-4"
          onSubmit={(event) => {
            event.preventDefault()
            mute.mutate()
          }}
        >
          <DialogHeader>
            <DialogTitle>Mute offline alerts</DialogTitle>
            <DialogDescription>
              {target.name}: new offline alerts of {muteCovers[target.type]} stay hidden until the mute ends. Alerts that are
              already open stay, and automations keep running.
            </DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="mute-length">For how long</FieldLabel>
              <DurationPicker
                id="mute-length"
                className="w-full"
                value={length}
                onValueChange={setLength}
                options={[...muteLengths, { value: "until", label: "Until a date and time" }]}
              />
            </Field>
            {length === "until" && (
              <TextField
                label="Until"
                type="datetime-local"
                required
                min={localTime(Date.now())}
                max={localTime(Date.now() + longestMute)}
                value={until}
                help="At most 30 days ahead, in your time zone."
                error={untilError}
                onChange={(event) => setUntil(event.target.value)}
              />
            )}
            <TextareaField
              label="Reason"
              optional
              maxLength={500}
              rows={2}
              value={reason}
              placeholder="Replacing the pump"
              error={reasonError}
              onChange={(event) => setReason(event.target.value)}
            />
          </FieldGroup>
          {!(untilError && length === "until") && !reasonError && <RequestError error={mute.error} />}
          <DialogFooter>
            <Button type="button" variant="outline" disabled={mute.isPending} onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" disabled={mute.isPending}>
              {mute.isPending ? "Muting…" : "Mute"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

const kinds: Record<MuteTargetType, string> = { device: "Device", gateway: "Gateway", place: "Place", profile: "Profile" }

/** What is muted now, over the list of alerts (FR-028); nothing while nothing is. */
export function ActiveMutes({ org, canManage }: { org: string; canManage: boolean }) {
  const mutes = useConnectivityMutes(org).data ?? []
  if (!mutes.length) return null
  return (
    <Collapsible asChild>
      <Panel aria-label="Muted offline alerts" className="px-4 py-2.5">
        <CollapsibleTrigger asChild>
          <Button variant="link" className="link-target group/mutes h-auto max-w-full justify-start gap-1.5 p-0 text-start whitespace-normal text-foreground">
            <BellOffIcon aria-hidden="true" />
            {mutes.length === 1 ? "1 mute of offline alerts" : `${mutes.length.toLocaleString()} mutes of offline alerts`}
            <ChevronDownIcon aria-hidden="true" className="transition-transform group-data-[state=open]/mutes:rotate-180" />
          </Button>
        </CollapsibleTrigger>
        <CollapsibleContent>
          <ul aria-label="Active mutes" className="mt-2.5 flex flex-col border-t">
            {mutes.map((mute) => (
              <li key={mute.uuid} className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b py-2 last:border-b-0 last:pb-0.5">
                <span className="min-w-0 flex-1 basis-56">
                  <TargetName org={org} target={mute.target} />
                  <span className="block text-meta break-words text-muted-foreground">
                    {[kinds[mute.target.type], muteWhy(mute)].filter(Boolean).join(" · ")}
                  </span>
                </span>
                <span className="text-meta text-muted-foreground tabular-nums">Until {untilText(mute.until)}</span>
                {canManage && <EndMute org={org} mute={mute} />}
              </li>
            ))}
          </ul>
        </CollapsibleContent>
      </Panel>
    </Collapsible>
  )
}
