import { useCallback, useEffect, useId, useState, type ReactNode } from "react"
import { ApiError, type PlatformPreference, type PlatformSetting, type PlatformSwitch } from "@iot-os/api-client"
import { Alert, AlertDescription, AlertTitle } from "@iot-os/ui/components/alert"
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@iot-os/ui/components/alert-dialog"
import { Button } from "@iot-os/ui/components/button"
import { Field, FieldContent, FieldDescription, FieldLabel } from "@iot-os/ui/components/field"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { PageHeader } from "@iot-os/ui/components/page-header"
import { Panel, PanelContent, PanelDescription, PanelHeader, PanelTitle } from "@iot-os/ui/components/panel"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import { Switch } from "@iot-os/ui/components/switch"
import { Link } from "react-router-dom"
import { toast } from "sonner"
import { PreferenceDialog, preferences, shownValue } from "../components/PreferenceDialog"
import { apiClient } from "../lib/api-client"
import { errorMessage } from "../lib/errors"

const counted = (count: number, one: string, many: string) => (count === 1 ? `1 ${one}` : `${count.toLocaleString()} ${many}`)

const connectionsStop = (count = 0) =>
  count ? `${counted(count, "connection stops", "connections stop")} working. Connections are kept, and work again when you turn this on.` : "There are no connections now."

const redeploys = "The adapters that write are deployed again, which can interrupt their readings for a moment."

type About = {
  name: string
  description: string
  /** What turning it off stops; without it, turning it off is not asked about. */
  off?: (setting: PlatformSwitch) => string
  /** What turning it on sets going, where that needs a question too. */
  on?: string
  /** No server value: it starts off everywhere, whatever the environment says (spec 055). */
  fixed?: boolean
}

const features: Record<PlatformSwitch["key"], About> = {
  agents: {
    name: "AI agents",
    description: "People connect assistants such as Claude or ChatGPT to their organization's devices and data. Each organization also has its own switch.",
    off: ({ effects }) =>
      `No agent can read or prepare anything, and nobody can connect one. ${connectionsStop(effects.connections)}`,
  },
  partner_connections: {
    name: "Partner connections",
    description: "An organization's own applications act for the people who connect to them. Each organization also has its own switch.",
    off: ({ effects }) =>
      `No application can act for a person, and nobody can connect one. ${connectionsStop(effects.connections)}`,
  },
  sign_in_apps: {
    name: "Sign-in apps",
    description: "People sign in to other applications with their account here.",
    off: ({ effects }) =>
      effects.applications
        ? `Nobody can sign in to ${counted(effects.applications, "application", "applications")} with their account here. People already signed in stay so until the application asks again. Applications and approvals are kept, and work again when you turn this on.`
        : "Nobody can sign in to another application with their account here, and none can be added. There are none now.",
  },
  assistant: {
    name: "Assistant",
    description: "The portal's own assistant helps people set up devices, dashboards and automations.",
    off: () =>
      "Nobody can start a new reply in any organization. Conversations are kept, and can go on when you turn this on. Everything else in the portal works without the assistant.",
  },
  assistant_help: {
    name: "Answers about the portal",
    description: "The assistant also answers questions about using the portal, from its guides.",
  },
  building_writes: {
    name: "Writing to buildings",
    description: "Commands from the platform reach a building's own equipment. Each organization and each of its connections also has its own switch.",
    off: ({ effects }) =>
      `No command reaches a building's equipment, from a person or an automation, in any organization. ${
        effects.overrides_in_force
          ? `${counted(effects.overrides_in_force, "override is", "overrides are")} in force: the platform cannot put that equipment back on automatic until you turn this on again.`
          : "No equipment is held off automatic now."
      } ${redeploys}`,
    on: `Commands will reach real equipment, wherever an organization and its connection allow writing too. ${redeploys}`,
  },
  product_analytics: {
    name: "Product analytics",
    description: "Shows how people use the portal, in a PostHog project, so that it can be improved. This release does not record anything yet.",
    off: () => "Nothing more is recorded or sent, in any organization. What PostHog already has stays there.",
    on: "This release does not record anything yet. A later one will send what people do on dashboards and alerts to PostHog, without names, emails, readings or anything they type. Organizations are included unless they turn it off, except those whose account has set up its own brand. People are told before anything is recorded, and can turn it off for themselves.",
    fixed: true,
  },
}

/** What a missing prerequisite asks of the person. */
const missing: Record<NonNullable<PlatformSetting["unavailable_reason"]>, ReactNode> = {
  no_signing_keys: "The platform has no signing keys. Deploying the platform creates them.",
  no_provider_key: (
    <>
      The assistant&apos;s provider has no key. Add one on the{" "}
      <Link to="/settings/assistant" className="underline underline-offset-4">
        AI assistant
      </Link>{" "}
      page.
    </>
  ),
  assistant_off: "The assistant is off.",
  adapters_not_installed: "Device adapters are not installed on this server.",
  no_analytics_key: "There is no PostHog project key. Add it below.",
  no_privacy_notice: "There is no privacy notice's address. Add it below.",
}

const isSwitch = (setting: PlatformSetting): setting is PlatformSwitch => setting.key in features
const isPreference = (setting: PlatformSetting): setting is PlatformPreference => setting.key in preferences

const forAnalytics = ({ key }: PlatformPreference) => key === "product_analytics_key" || key === "product_analytics_region" || key === "privacy_notice_url"

/** The preferences, by the panel they are in. */
const groups: { id: string; title: string; description: string; holds: (setting: PlatformPreference) => boolean }[] = [
  { id: "preferences-title", title: "Name, links and map", description: "Pages that are open show a change when they are next loaded.", holds: (setting) => !forAnalytics(setting) },
  { id: "analytics-title", title: "Product analytics", description: "Where activity is sent, and what people are told. The project key and the privacy notice are needed before it can be turned on.", holds: forAnalytics },
]

/** A change waiting for the person: a value to save, or null to follow the server. */
type Change = { setting: PlatformSwitch; value: boolean | null }

const becomes = ({ setting, value }: Change) => value ?? setting.server_value

/** What the person is told before the change, or nothing when it is made at once. */
function question(change: Change) {
  if (becomes(change) === change.setting.value) return undefined
  const { on, off } = features[change.setting.key]
  return becomes(change) ? on : off?.(change.setting)
}

/**
 * The platform's features and preferences, which a super administrator changes without
 * touching the server (spec 049). `onChanged` lets the app around the page follow, such as its menu.
 */
export function PlatformFeaturesPage({ onChanged }: { onChanged: () => void }) {
  const [settings, setSettings] = useState<PlatformSetting[] | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [busy, setBusy] = useState(false)
  const [asking, setAsking] = useState<Change | null>(null)
  const [editing, setEditing] = useState<PlatformPreference | null>(null)

  const load = useCallback(async () => {
    try {
      setSettings(await apiClient.platformSettings())
      setError(null)
    } catch (reason) {
      setError(reason)
    }
  }, [])
  useEffect(() => void load(), [load])

  const keep = (saved: PlatformSetting) => setSettings((current) => current?.map((each) => (each.key === saved.key ? saved : each)) ?? null)

  async function follow(setting: PlatformPreference) {
    setBusy(true)
    setError(null)
    try {
      keep(await apiClient.resetPlatformSetting(setting))
      toast.success(`${preferences[setting.key].name} follows the server`)
    } catch (reason) {
      setError(reason)
    } finally {
      setBusy(false)
    }
  }

  async function apply({ setting, value }: Change) {
    setBusy(true)
    setError(null)
    try {
      const saved = value === null ? await apiClient.resetPlatformSetting(setting) : await apiClient.savePlatformSetting(setting, value)
      keep(saved)
      // Whether the assistant is on decides what can be said of its answers.
      if (saved.key === "assistant") void load()
      const { name } = features[setting.key]
      toast.success(value === null ? `${name} follows the server: ${saved.value ? "on" : "off"}` : `${name} turned ${saved.value ? "on" : "off"}`)
      onChanged()
    } catch (reason) {
      setError(reason)
    } finally {
      setAsking(null)
      setBusy(false)
    }
  }

  /** Turning a feature off is asked about first, where it stops something, and so is letting commands reach equipment. */
  function change(next: Change) {
    if (question(next)) setAsking(next)
    else void apply(next)
  }
  const turningOn = Boolean(asking && becomes(asking))

  return (
    <>
      <PageHeader title="Platform features" />
      <div className="flex w-full max-w-3xl flex-col gap-6 p-4 md:p-(--page-gutter)">
        {Boolean(error) && (
          <Alert variant="destructive">
            <AlertTitle>{settings ? "The change was not saved" : "Could not load the platform's features"}</AlertTitle>
            <AlertDescription>
              {errorMessage(error)}
              {(!settings || (error instanceof ApiError && error.status === 409)) && (
                <Button variant="outline" size="sm" onClick={() => void load()}>
                  {settings ? "Load the saved settings" : "Try again"}
                </Button>
              )}
            </AlertDescription>
          </Alert>
        )}
        {(settings || !error) && (
          <Panel aria-labelledby="features-title" aria-busy={!settings}>
            <PanelHeader className="flex-col items-start gap-0.5 py-3">
              <PanelTitle id="features-title">What this platform offers</PanelTitle>
              <PanelDescription>Turned on or off for every organization. A change applies everywhere within 10 seconds.</PanelDescription>
            </PanelHeader>
            <PanelContent flush>
              {settings ? (
                <ul className="divide-y">
                  {settings
                    .filter(isSwitch)
                    .map((setting) => (
                      <Feature key={setting.key} setting={setting} busy={busy} onChange={(value) => change({ setting, value })} />
                    ))}
                </ul>
              ) : (
                <div role="status" aria-label="Loading the platform's features" className="flex flex-col gap-4 p-4">
                  {[1, 2, 3].map((row) => (
                    <Skeleton key={row} className="h-16" />
                  ))}
                </div>
              )}
            </PanelContent>
          </Panel>
        )}
        {groups.map(({ id, title, description, holds }) => {
          const held = settings?.filter(isPreference).filter(holds) ?? []
          return (
            held.length > 0 && (
              <Panel key={id} aria-labelledby={id}>
                <PanelHeader className="flex-col items-start gap-0.5 py-3">
                  <PanelTitle id={id}>{title}</PanelTitle>
                  <PanelDescription>{description}</PanelDescription>
                </PanelHeader>
                <PanelContent flush>
                  <ul className="divide-y">
                    {held.map((setting) => (
                      <Preference key={setting.key} setting={setting} busy={busy} onEdit={() => setEditing(setting)} onFollow={() => void follow(setting)} />
                    ))}
                  </ul>
                </PanelContent>
              </Panel>
            )
          )
        })}
      </div>
      {editing && (
        <PreferenceDialog
          setting={editing}
          onClose={() => setEditing(null)}
          onStale={() => void load()}
          onSaved={(saved) => {
            keep(saved)
            // Product analytics cannot be turned on without these.
            if (saved.key === "product_analytics_key" || saved.key === "privacy_notice_url") void load()
            setEditing(null)
            setError(null)
            toast.success(`${preferences[editing.key].name} saved`)
          }}
        />
      )}
      <AlertDialog open={asking !== null} onOpenChange={(open) => !open && !busy && setAsking(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{asking && `Turn ${turningOn ? "on" : "off"} ${features[asking.setting.key].name}?`}</AlertDialogTitle>
            <AlertDialogDescription>{asking && question(asking)}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
            <Button variant={turningOn ? "default" : "destructive"} disabled={busy} onClick={() => asking && void apply(asking)}>
              {turningOn ? (busy ? "Turning on…" : "Turn on") : busy ? "Turning off…" : "Turn off"}
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}

/** Where a setting's value comes from, who changed it, and the way back to the server's, where it has one. */
function Origin({ setting, name, server, fixed, disabled, onFollow }: { setting: PlatformSetting; name: string; server?: string; fixed?: boolean; disabled: boolean; onFollow: () => void }) {
  return (
    <div className="flex flex-wrap items-center gap-x-2 text-meta text-muted-foreground">
      <span className="min-w-0 break-words">
        {setting.source === "saved" ? "Set here" : fixed ? "Not changed yet" : "Follows the server's value"}
        {setting.updated_at && (
          <>
            , changed{setting.updated_by && ` by ${setting.updated_by.name}`} <RelativeTime at={setting.updated_at} />
          </>
        )}
        {setting.source === "saved" && !fixed && server !== undefined && `. The server's value is ${server}`}.
      </span>
      {setting.source === "saved" && !fixed && (
        <Button variant="link" size="sm" className="h-auto px-0 text-meta" disabled={disabled} aria-label={`Use the server's value for ${name}`} onClick={onFollow}>
          Use the server&apos;s value
        </Button>
      )}
    </div>
  )
}

function Preference({ setting, busy, onEdit, onFollow }: { setting: PlatformPreference; busy: boolean; onEdit: () => void; onFollow: () => void }) {
  const { name, description, fixed } = preferences[setting.key]
  const value = shownValue(setting, setting.value)
  const differs = shownValue(setting, setting.server_value) !== value

  return (
    <li className="flex items-start gap-4 p-4">
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <h3 className="text-body font-medium">{name}</h3>
        <p className="text-body text-muted-foreground">{description}</p>
        <p className="text-body break-words">{value}</p>
        <Origin setting={setting} name={name} fixed={fixed} server={differs ? shownValue(setting, setting.server_value, { inSentence: true }) : undefined} disabled={busy} onFollow={onFollow} />
      </div>
      <Button variant="outline" size="sm" disabled={busy} aria-label={`Edit ${name}`} onClick={onEdit}>
        Edit
      </Button>
    </li>
  )
}

function Feature({ setting, busy, onChange }: { setting: PlatformSwitch; busy: boolean; onChange: (value: boolean | null) => void }) {
  const id = useId()
  const { name, description, fixed } = features[setting.key]
  const reason = setting.unavailable_reason && missing[setting.unavailable_reason]
  // It can always be turned off.
  const locked = !setting.value && !setting.available

  return (
    <li className="p-4">
      <Field orientation="horizontal" className="gap-4">
        <FieldContent className="gap-1">
          <FieldLabel htmlFor={id}>{name}</FieldLabel>
          <FieldDescription id={`${id}-about`}>{description}</FieldDescription>
          {reason && (
            <p id={`${id}-reason`} className="text-meta">
              <StatusMark tone={setting.working ? "warning" : "critical"} className="whitespace-normal">
                {setting.working ? "Cannot be turned on yet." : "On, but not working."} {reason}
              </StatusMark>
            </p>
          )}
          <Origin
            setting={setting}
            name={name}
            fixed={fixed}
            server={setting.server_value === setting.value ? undefined : setting.server_value ? "on" : "off"}
            disabled={busy || (locked && setting.server_value)}
            onFollow={() => onChange(null)}
          />
        </FieldContent>
        <Switch
          id={id}
          checked={setting.value}
          disabled={busy || locked}
          aria-describedby={reason ? `${id}-about ${id}-reason` : `${id}-about`}
          onCheckedChange={onChange}
        />
      </Field>
    </li>
  )
}
