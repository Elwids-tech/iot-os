import { useState, type FormEvent } from "react"
import { ApiError, addressesIn, type PlatformPreference, type PlatformSetting } from "@iot-os/api-client"
import { Alert, AlertDescription } from "@iot-os/ui/components/alert"
import { Button } from "@iot-os/ui/components/button"
import { ChoiceCard } from "@iot-os/ui/components/choice-card"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { FieldGroup } from "@iot-os/ui/components/field"
import { TextField, TextareaField } from "@iot-os/ui/components/form-fields"
import { RadioGroup } from "@iot-os/ui/components/radio-group"
import { AlertCircleIcon } from "lucide-react"
import { useDiscardGuard } from "../hooks/use-discard-guard"
import { apiClient } from "../lib/api-client"
import { errorMessage, fieldMessages, validationErrors } from "../lib/errors"

type About = {
  name: string
  description: string
  /** What an empty value means; without it, there must be one. */
  none?: string
  placeholder?: string
  /** What the text is, where it is not an address (which may be empty) or a name (which may not). */
  text?: { label: string; help: string; maxLength: number }
  /** The values there are, for one that is chosen. */
  choices?: { value: string; title: string; description: string }[]
  /** No server value: it starts the same everywhere, whatever the environment says (spec 055). */
  fixed?: boolean
}

export const preferences: Record<PlatformPreference["key"], About> = {
  platform_name: {
    name: "Platform name",
    description: "Shown on the sign-in pages, and after Powered by on a customer's own address. Account emails keep the server's name.",
  },
  platform_url: {
    name: "Website",
    description: "Where Powered by links to.",
    none: "No link",
    placeholder: "https://www.example.com",
  },
  agent_redirect_domains: {
    name: "Return addresses for AI agents",
    description: "Where an agent may send people back to after they connect it. Agents that are already registered keep working.",
  },
  map_style_url: {
    name: "Map style",
    description: "The background of every map.",
    none: "The built-in map",
    placeholder: "https://maps.example.com/style.json",
  },
  product_analytics_key: {
    name: "PostHog project key",
    description: "Which PostHog project activity is sent to. It is on the project's settings page, and is not a secret.",
    none: "No key",
    placeholder: "phc_…",
    text: { label: "Project key", help: "Starts with phc_. PostHog does not say when a key is wrong, so check its live view after you turn product analytics on.", maxLength: 100 },
    fixed: true,
  },
  product_analytics_region: {
    name: "PostHog region",
    description: "Where PostHog keeps the activity. It must be the project's own region.",
    choices: [
      { value: "eu", title: "European Union", description: "Kept in Frankfurt." },
      { value: "us", title: "United States", description: "Kept in Virginia." },
    ],
    fixed: true,
  },
  privacy_notice_url: {
    name: "Privacy notice",
    description: "The page that tells people what is recorded about them and why.",
    none: "No address",
    placeholder: "https://www.example.com/privacy",
    fixed: true,
  },
}

/** A value as the page says it, or as it stands within a sentence. */
export function shownValue({ key }: Pick<PlatformPreference, "key">, value: PlatformPreference["value"], { inSentence = false } = {}) {
  const given = typeof value === "string" ? value : value.includes("*") ? "" : value.join(", ")
  if (given) return preferences[key].choices?.find((choice) => choice.value === given)?.title ?? given
  const words = typeof value !== "string" && value.length ? "Any address" : (preferences[key].none ?? "None")
  return inSentence ? words.charAt(0).toLowerCase() + words.slice(1) : words
}

/** Changes one of the platform's preferences (spec 049 US4). The API judges the value. */
export function PreferenceDialog({
  setting,
  onClose,
  onSaved,
  onStale,
}: {
  setting: PlatformPreference
  onClose: () => void
  onSaved: (saved: PlatformSetting) => void
  /** Somebody else changed it: the settings are read again. */
  onStale: () => void
}) {
  const { name, description, none, placeholder, text: about, choices } = preferences[setting.key]
  const list = typeof setting.value !== "string"
  const anyBefore = typeof setting.value !== "string" && setting.value.includes("*")
  const before = typeof setting.value === "string" ? setting.value : anyBefore ? "" : setting.value.join("\n")
  const [text, setText] = useState(before)
  const [any, setAny] = useState(anyBefore)
  const [problem, setProblem] = useState<string | null>(null)
  const [formError, setFormError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const dirty = text !== before || any !== anyBefore
  const { guard, dialog } = useDiscardGuard(dirty && !busy, { title: "Discard your change?", description: `${name} is not saved.` })
  const close = () => !busy && guard(onClose)

  async function submit(event: FormEvent) {
    event.preventDefault()
    setFormError(null)
    const missing = list ? !any && addressesIn(text).length === 0 : !none && !text.trim()
    setProblem(missing ? (list ? "Enter at least one address." : "Enter a name.") : null)
    if (missing) return
    setBusy(true)
    try {
      onSaved(await apiClient.savePlatformSetting(setting, list ? (any ? ["*"] : addressesIn(text)) : text.trim()))
    } catch (error) {
      const refused = fieldMessages(validationErrors(error), "value")?.[0]
      if (refused) setProblem(refused)
      else setFormError(errorMessage(error))
      if (error instanceof ApiError && error.status === 409) onStale()
      setBusy(false)
    }
  }

  return (
    <>
      <Dialog open onOpenChange={(open) => !open && close()}>
        <DialogContent className="max-h-[90svh] overflow-y-auto sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{name}</DialogTitle>
            <DialogDescription>{description}</DialogDescription>
          </DialogHeader>
          <form className="flex flex-col gap-6" noValidate onSubmit={(event) => void submit(event)}>
            <FieldGroup>
              {list && (
                <RadioGroup aria-label="Which addresses" value={any ? "any" : "some"} onValueChange={(value) => setAny(value === "any")} className="gap-2">
                  <ChoiceCard value="any" title="Any address" description="People see the address before they approve an agent." />
                  <ChoiceCard value="some" title="Only these addresses" description="A new agent that returns anywhere else is refused." />
                </RadioGroup>
              )}
              {list ? (
                !any && (
                  <TextareaField
                    label="Addresses"
                    rows={4}
                    value={text}
                    placeholder={"https://claude.ai\nhttp://localhost"}
                    help="One on each line. Everything under an address counts too. http://localhost is for apps on a person's own computer."
                    error={problem}
                    onChange={(event) => setText(event.target.value)}
                  />
                )
              ) : choices ? (
                <RadioGroup aria-label={name} value={text} onValueChange={setText} className="gap-2">
                  {choices.map((choice) => (
                    <ChoiceCard key={choice.value} {...choice} />
                  ))}
                </RadioGroup>
              ) : (
                <TextField
                  label={about?.label ?? (none ? "Address" : "Name")}
                  type={none && !about ? "url" : "text"}
                  maxLength={about?.maxLength ?? (none ? 2000 : 60)}
                  value={text}
                  placeholder={placeholder}
                  help={about?.help ?? (none ? `Starts with https://. Leave it empty for ${shownValue(setting, "", { inSentence: true })}.` : "Up to 60 characters.")}
                  error={problem}
                  onChange={(event) => setText(event.target.value)}
                />
              )}
              {formError && (
                <Alert variant="destructive">
                  <AlertCircleIcon />
                  <AlertDescription>{formError}</AlertDescription>
                </Alert>
              )}
            </FieldGroup>
            <DialogFooter>
              <Button type="button" variant="outline" disabled={busy} onClick={close}>
                Cancel
              </Button>
              <Button type="submit" disabled={busy || !dirty}>
                {busy ? "Saving…" : "Save"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
      {dialog}
    </>
  )
}
