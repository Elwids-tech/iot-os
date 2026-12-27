import { useState, type FormEvent } from "react"
import { ApiError, addressesIn, noticeAddressProblem, noticeFailureText, returnAddressProblem, type PlatformSignInApplication, type RegisteredSignInApplication } from "@iot-os/api-client"
import { Alert, AlertDescription } from "@iot-os/ui/components/alert"
import { Button } from "@iot-os/ui/components/button"
import { ChoiceCard } from "@iot-os/ui/components/choice-card"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { FieldGroup, FieldLegend, FieldSet } from "@iot-os/ui/components/field"
import { SwitchField, TextField, TextareaField, ValueField } from "@iot-os/ui/components/form-fields"
import { RadioGroup } from "@iot-os/ui/components/radio-group"
import { SignOutAddresses } from "@iot-os/ui/components/sign-out-addresses"
import { AlertCircleIcon } from "lucide-react"
import { useDiscardGuard } from "../hooks/use-discard-guard"
import { apiClient } from "../lib/api-client"
import { errorMessage, fieldMessages, validationErrors } from "../lib/errors"

/**
 * Adds a sign-in app of the platform, or changes the name and return addresses of one
 * (spec 052 US3). Only a super administrator may add one that asks nobody.
 */
export function SignInAppDialog({
  app,
  superAdministrator,
  onClose,
  onSaved,
  onStale,
}: {
  app: PlatformSignInApplication | null
  superAdministrator: boolean
  onClose: () => void
  onSaved: (app: RegisteredSignInApplication) => void
  /** Somebody else changed it: the list is read again. */
  onStale: () => void
}) {
  const before = app?.redirect_uris.join("\n") ?? ""
  const [name, setName] = useState(app?.name ?? "")
  const [kind, setKind] = useState<"server" | "device">("server")
  const [trusted, setTrusted] = useState(false)
  const [returns, setReturns] = useState(before)
  const afterBefore = app?.post_logout_redirect_uris?.join("\n") ?? ""
  const noticeBefore = app?.backchannel_logout_uri ?? ""
  const [after, setAfter] = useState(afterBefore)
  const [notice, setNotice] = useState(noticeBefore)
  const [checked, setChecked] = useState(false)
  const [errors, setErrors] = useState<Record<string, string[]> | null>(null)
  const [formError, setFormError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const addresses = addressesIn(returns)
  const problem = returnAddressProblem(addresses)
  const afterProblem = returnAddressProblem(addressesIn(after), { optional: true })
  const noticeProblem = noticeAddressProblem(notice.trim(), addresses)
  const signingOut = {
    ...(after !== afterBefore ? { post_logout_redirect_uris: addressesIn(after) } : {}),
    ...(notice !== noticeBefore ? { backchannel_logout_uri: notice.trim() || null } : {}),
  }
  const dirty = after !== afterBefore || notice !== noticeBefore || name !== (app?.name ?? "") || returns !== before || kind !== "server" || trusted
  const { guard, dialog } = useDiscardGuard(dirty && !busy, { title: "Discard your changes?", description: "This app is not saved." })
  const close = () => !busy && guard(onClose)

  async function submit(event: FormEvent) {
    event.preventDefault()
    setChecked(true)
    if (!name.trim() || problem || afterProblem || noticeProblem) return
    setBusy(true)
    setErrors(null)
    setFormError(null)
    try {
      onSaved(
        app
          ? await apiClient.changeSignInApplication(null, app.uuid, { revision: app.revision, name: name.trim(), redirect_uris: addresses, ...signingOut })
          : await apiClient.registerSignInApplication(null, { name: name.trim(), confidential: kind === "server", redirect_uris: addresses, ...signingOut, ...(trusted ? { trusted } : {}) }),
      )
    } catch (error) {
      const invalid = validationErrors(error)
      if (invalid && Object.keys(invalid).length) setErrors(invalid)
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
            <DialogTitle>{app ? `Edit ${app.name}` : "Add a sign-in app"}</DialogTitle>
            <DialogDescription>
              {app ? "People stay signed in to it." : "Anyone with an account here can sign in to it as soon as it is added."}
            </DialogDescription>
          </DialogHeader>
          <form className="flex flex-col gap-6" noValidate onSubmit={(event) => void submit(event)}>
            <FieldGroup>
              <TextField
                label="Name"
                maxLength={100}
                value={name}
                help="People see it when they sign in."
                error={checked && !name.trim() ? "Enter a name." : fieldMessages(errors, "name")?.[0]}
                onChange={(event) => setName(event.target.value)}
              />
              {!app && (
                <FieldSet>
                  <FieldLegend variant="label">Where it runs</FieldLegend>
                  <RadioGroup value={kind} onValueChange={(value) => setKind(value as "server" | "device")} className="gap-2">
                    <ChoiceCard value="server" title="On a server" description="It gets a secret, which its server keeps." />
                    <ChoiceCard value="device" title="In a browser or on a device" description="It cannot keep a secret, so it gets none and must use PKCE." />
                  </RadioGroup>
                </FieldSet>
              )}
              <TextareaField
                label="Return addresses"
                rows={3}
                value={returns}
                placeholder="https://status.example.com/oauth/callback"
                help="One on each line, up to 5, exactly as the app gives them. It may call them redirect or callback URLs."
                error={(checked ? problem : undefined) ?? fieldMessages(errors, "redirect_uris")?.[0]}
                onChange={(event) => setReturns(event.target.value)}
              />
              <SignOutAddresses
                returns={after}
                onReturnsChange={setAfter}
                returnsError={(checked ? afterProblem : undefined) ?? fieldMessages(errors, "post_logout_redirect_uris")?.[0]}
                notice={notice}
                onNoticeChange={setNotice}
                noticeError={(checked ? noticeProblem : undefined) ?? fieldMessages(errors, "backchannel_logout_uri")?.[0]}
                failure={app?.sign_out_notice_failure ? noticeFailureText(app.sign_out_notice_failure) : undefined}
              />
              {!app && superAdministrator && (
                <SwitchField
                  label="Sign people in without asking"
                  description="Only for an app you run yourself. It learns a person's name and email address the first time they open it. You cannot change this later."
                  checked={trusted}
                  onCheckedChange={setTrusted}
                />
              )}
              {app && <ValueField label="Issuer" value={app.issuer} mono copy />}
              {app && <ValueField label="Client ID" value={app.client_id} mono copy />}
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
              <Button type="submit" disabled={busy || (app !== null && !dirty)}>
                {busy ? "Saving…" : app ? "Save" : "Add app"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
      {dialog}
    </>
  )
}
