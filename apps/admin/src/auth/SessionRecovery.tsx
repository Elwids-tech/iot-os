import { FormEvent, useEffect, useRef, useState } from "react"
import { ApiError, TwoStepRequiredError, type AuthenticatedUser } from "@iot-os/api-client"
import { PasskeySignInButton } from "@iot-os/auth/PasskeySignInButton"
import { TwoStepChallenge } from "@iot-os/auth/TwoStepChallenge"
import { Button } from "@iot-os/ui/components/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { Field, FieldError, FieldGroup, FieldLabel } from "@iot-os/ui/components/field"
import { Input } from "@iot-os/ui/components/input"
import { apiClient } from "../lib/api-client"
import { securitySettingsUrl } from "../lib/portal"

/**
 * Watches for the session ending under an open page. `expired` asks for the sign-in
 * dialog; reads refused meanwhile wait, and `settle(true)` sends them again. `settle(false)`
 * fails them: someone else signed in, or nobody will.
 */
export function useSessionRecovery() {
  const [expired, setExpired] = useState(false)
  const waiting = useRef<{ promise: Promise<boolean>; resolve: (signedIn: boolean) => void } | null>(null)

  useEffect(() => {
    const expire = () => setExpired(true)
    window.addEventListener("iot-session-expired", expire)
    apiClient.waitForSession = () => {
      if (!waiting.current) {
        let resolve: (signedIn: boolean) => void = () => {}
        const promise = new Promise<boolean>((done) => (resolve = done))
        waiting.current = { promise, resolve }
      }
      return waiting.current.promise
    }
    return () => {
      window.removeEventListener("iot-session-expired", expire)
      apiClient.waitForSession = null
    }
  }, [])

  function settle(signedIn: boolean) {
    setExpired(false)
    if (signedIn) apiClient.sessionRestored()
    waiting.current?.resolve(signedIn)
    waiting.current = null
  }

  return { expired, settle }
}

/** Signs the person in again over the page they were on, so what they typed stays. */
export function SessionRecovery({
  email,
  onSignedIn,
  onSignOut,
}: {
  email: string
  onSignedIn: (user: AuthenticatedUser) => void
  onSignOut: () => void
}) {
  const [password, setPassword] = useState("")
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  // Two-step sign-in (spec 034): the password was right and a code is due.
  const [twoStep, setTwoStep] = useState<TwoStepRequiredError | null>(null)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    // The dialog is a portal, but React still bubbles its events to the page's own forms.
    event.stopPropagation()
    setError(null)
    setBusy(true)
    try {
      onSignedIn(await apiClient.login({ email, password }))
    } catch (reason) {
      if (reason instanceof TwoStepRequiredError) setTwoStep(reason)
      else if (reason instanceof ApiError && (reason.status === 422 || reason.status === 429)) {
        const payload = reason.payload as { message?: string } | null
        setError(payload?.message ?? "Check your password and try again.")
      } else setError("We could not sign you in. Please try again.")
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open>
      <DialogContent
        showCloseButton={false}
        onEscapeKeyDown={(event) => event.preventDefault()}
        onPointerDownOutside={(event) => event.preventDefault()}
      >
        {twoStep ? (
          <TwoStepChallenge
            apiClient={apiClient}
            methods={twoStep.methods}
            securityHref={securitySettingsUrl}
            variant="dialog"
            onSignedIn={onSignedIn}
            onStartAgain={() => {
              setPassword("")
              setTwoStep(null)
            }}
          />
        ) : (
          <>
            <DialogHeader>
              <DialogTitle>Restore your session</DialogTitle>
              <DialogDescription>
                Your page is still here. Sign in again as {email} to continue. Signing out discards anything unsaved.
              </DialogDescription>
            </DialogHeader>
            <form onSubmit={submit}>
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="recovery-password">Password</FieldLabel>
                  <Input
                    id="recovery-password"
                    type="password"
                    autoComplete="current-password"
                    autoFocus
                    required
                    value={password}
                    onChange={(event) => setPassword(event.target.value)}
                  />
                </Field>
                <FieldError errors={error ? [{ message: error }] : undefined} />
                <PasskeySignInButton apiClient={apiClient} remember={() => false} onSignedIn={onSignedIn} />
              </FieldGroup>
              <DialogFooter className="mt-5">
                <Button type="button" variant="outline" disabled={busy} onClick={onSignOut}>
                  Sign out
                </Button>
                <Button type="submit" disabled={busy}>
                  {busy ? "Signing in…" : "Restore session"}
                </Button>
              </DialogFooter>
            </form>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}
