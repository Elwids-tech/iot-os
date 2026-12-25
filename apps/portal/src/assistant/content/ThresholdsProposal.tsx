import { useId, useState, type ReactNode } from "react"
import type { AssistantThresholds, AssistantThresholdsProposal, ThresholdDefinition } from "@iot-os/api-client"
import { ActionCard } from "@iot-os/ui/components/action-card"
import { Button } from "@iot-os/ui/components/button"
import { ColorMark } from "@iot-os/ui/components/color-mark"
import { Label } from "@iot-os/ui/components/label"
import { RadioGroup, RadioGroupItem } from "@iot-os/ui/components/radio-group"
import { GaugeIcon } from "lucide-react"
import { toast } from "sonner"
import { LEVEL_COLORS, bandColor } from "../../dashboards/model"
import { api } from "../../lib/api"
import { useForgetThresholds } from "../../thresholds/ThresholdForm"
import { LEVELS, summaryOf } from "../../thresholds/model"
import { useAssistant } from "../session"
import { whyNot } from "./DashboardDraft"
import { Decided } from "./Decided"

/*
 * Thresholds the assistant proposes (spec 048 story 8): the person sees each row, what it
 * is based on and which devices it affects, and saves or discards. Nothing is saved before.
 */

type Scope = "device" | "profile"
type Row = { key: string; name: string; when: string; level: string; color: string }

const levelName = (level: string) => LEVELS.find((item) => item.value === level)?.label ?? level

/** A proposed definition, one line a row, lowest first. */
export function proposedRows(definition: ThresholdDefinition, unit: string | null): Row[] {
  const amount = (value: number) => `${value}${unit ? ` ${unit}` : ""}`
  const color = (row: { color?: string; level: keyof typeof LEVEL_COLORS }) => bandColor(row.color ?? LEVEL_COLORS[row.level])
  if (definition.values)
    return definition.values.map((row) => ({
      key: row.value,
      name: row.label,
      when: row.value === "true" ? "when on" : row.value === "false" ? "when off" : `when ${row.value}`,
      level: levelName(row.level),
      color: color(row),
    }))
  const ranges = definition.ranges ?? []
  return ranges.map((row, index) => ({
    key: row.key ?? String(index),
    name: row.label,
    when: row.from !== null ? `from ${amount(row.from)}` : ranges[index + 1]?.from != null ? `below ${amount(ranges[index + 1].from!)}` : "any value",
    level: levelName(row.level),
    color: color(row),
  }))
}

function Reading({ item, scope }: { item: AssistantThresholds; scope: Scope | undefined }) {
  const { parameter, profile, device } = item
  const replaced = scope === "device" ? (item.current.device ?? item.current.profile) : item.current.profile
  const name = `${parameter.label}${parameter.unit ? ` (${parameter.unit})` : ""}`
  return (
    <section aria-label={name} className="flex basis-full flex-col gap-1 text-body">
      <p className="font-medium">
        {name} <span className="font-normal text-muted-foreground">· {profile.name}</span>
      </p>
      <ul className="flex flex-col gap-0.5">
        {proposedRows(item.definition, parameter.unit).map((row) => (
          <li key={row.key} className="flex items-center gap-2">
            <ColorMark color={row.color} />
            <span>{row.name}</span>
            <span className="text-muted-foreground">
              {row.when} · {row.level}
            </span>
          </li>
        ))}
      </ul>
      <p className="text-meta text-muted-foreground">Based on: {item.basis}</p>
      {replaced && <p className="text-meta text-muted-foreground">Replaces: {summaryOf(replaced, parameter.unit)}</p>}
      {!device && (
        <p className="text-meta text-muted-foreground">
          Every device that uses {profile.name} follows it ({profile.devices} now), unless it has its own.
        </p>
      )}
    </section>
  )
}

/** Whom a tagged device's thresholds are for. Nothing is chosen for them unless they said. */
function Whom({ items, value, onChange }: { items: AssistantThresholds[]; value: Scope | undefined; onChange: (scope: Scope) => void }) {
  const id = useId()
  const devices = [...new Set(items.map((item) => item.device!.name))]
  const profiles = new Map(items.map((item) => [item.profile.uuid, item.profile]))
  const all = [...profiles.values()].reduce((sum, profile) => sum + profile.devices, 0)
  const only = devices.length === 1 ? `Only ${devices[0]}` : `Only these ${devices.length} devices`
  const every = profiles.size === 1 ? `All ${all} devices that use ${items[0].profile.name}` : `All ${all} devices of their profiles`
  return (
    <RadioGroup aria-label="Which devices" className="basis-full" value={value ?? ""} onValueChange={(next) => onChange(next as Scope)}>
      {(
        [
          ["device", only],
          ["profile", every],
        ] as const
      ).map(([scope, text]) => (
        <div key={scope} className="flex items-center gap-2">
          <RadioGroupItem value={scope} id={`${id}-${scope}`} />
          <Label htmlFor={`${id}-${scope}`}>{text}</Label>
        </div>
      ))}
    </RadioGroup>
  )
}

function Waiting({ proposal, items }: { proposal: AssistantThresholdsProposal; items: AssistantThresholds[] }) {
  const { org, selected, busy, active, perform, refresh, requestId } = useAssistant()
  const forget = useForgetThresholds(org)
  const choose = items.filter((item) => item.device && item.profile.devices > 1)
  // The person chooses (FR-037). Only a change to thresholds a device already has of its own
  // starts chosen: what the assistant took them to mean does not.
  const [scope, setScope] = useState<Scope | undefined>(
    choose.length && choose.every((item) => item.current.device) ? "device" : undefined,
  )
  const decide = (decision: "approve" | "reject") =>
    perform(async () => {
      try {
        await api.assistantDecision(org, selected!, proposal.id, {
          decision,
          content_hash: proposal.content_hash,
          request_id: requestId(`${proposal.id}:${decision}:${scope ?? ""}`),
          ...(decision === "approve" && choose.length ? { scope } : {}),
        })
        if (decision === "approve") {
          await forget()
          toast.success("Thresholds saved")
        }
      } catch (reason) {
        throw new Error(whyNot(reason))
      } finally {
        // Refused, it may no longer be what waits: the conversation says so.
        await refresh()
      }
    })
  return (
    <ActionCard role="group" aria-label={proposal.summary} icon={GaugeIcon} label="Thresholds to review" title={proposal.summary}>
      {items.map((item) => (
        <Reading key={`${item.profile.uuid}:${item.parameter.uuid}:${item.device?.uuid ?? ""}`} item={item} scope={scope ?? item.applies_to ?? undefined} />
      ))}
      {choose.length > 0 && <Whom items={choose} value={scope} onChange={setScope} />}
      <Button size="sm" disabled={busy || active || (choose.length > 0 && !scope)} onClick={() => decide("approve")}>
        Save thresholds
      </Button>
      <Button size="sm" variant="outline" disabled={busy || active} onClick={() => decide("reject")}>
        Discard
      </Button>
    </ActionCard>
  )
}

/** Thresholds proposals where they belong in the conversation: what waits comes last. */
export function thresholdItems(proposals: AssistantThresholdsProposal[]) {
  const items: { id: string; at: string | undefined; content: ReactNode }[] = []
  for (const [at, proposal] of proposals.entries()) {
    // Emptied by the server when the person may no longer see what it was about.
    if (Array.isArray(proposal.changes)) continue
    // One that a later proposal took the place of says nothing more.
    if (proposal.status === "superseded" && at < proposals.length - 1) continue
    const pending = proposal.status === "pending"
    const what = proposal.summary.replace(/^Thresholds/, "thresholds")
    items.push({
      id: proposal.id,
      at: pending ? undefined : proposal.created_at,
      content: pending ? (
        <Waiting key={proposal.id} proposal={proposal} items={proposal.changes.items} />
      ) : (
        <Decided
          applied={proposal.status === "applied"}
          text={proposal.status === "applied" ? `Saved ${what}` : proposal.status === "dismissed" ? `Discarded ${what}` : `The ${what} were not saved`}
        />
      ),
    })
  }
  return items
}
