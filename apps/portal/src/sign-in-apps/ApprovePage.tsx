import { useEffect, useState, type ReactNode } from "react"
import { useSearchParams } from "react-router-dom"
import { useMutation, useQuery } from "@tanstack/react-query"
import { AtSignIcon, CornerDownLeftIcon, KeyRoundIcon, ShieldCheckIcon, UserIcon } from "lucide-react"
import { ApiError, type SignInAuthorization } from "@iot-os/api-client"
import { ConfirmIdentityForm } from "@iot-os/auth/ConfirmIdentityDialog"
import { Button } from "@iot-os/ui/components/button"
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@iot-os/ui/components/card"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { isAuthorizeUrl } from "../agents/model"
import { RequestError } from "../components/forms"
import { api, apiBaseUrl } from "../lib/api"

/**
 * /authorize: signing in to another application with an account here (spec 052, ADR-079).
 * The API sends the browser here to sign in (`return`), to prove who the person is again
 * (`again`), or to approve the request it is holding. Signed-out people see the portal's
 * sign-in first (Session) and come back here.
 */
export default function ApprovePage({ onOtherAccount }: { onOtherAccount: (url: string) => Promise<void> }) {
  const [params] = useSearchParams()
  const returnTo = params.get("return")
  return (
    <Page>
      {returnTo === null ? <Consent onOtherAccount={onOtherAccount} /> : params.get("again") ? <ProveAgain url={returnTo} /> : <Continue url={returnTo} />}
    </Page>
  )
}

function Page({ children }: { children: ReactNode }) {
  return (
    <main className="flex min-h-svh items-center justify-center p-5">
      <Card className="w-full max-w-md">{children}</Card>
    </main>
  )
}

function Message({ title, children }: { title: string; children: ReactNode }) {
  return (
    <CardHeader>
      <CardTitle>
        <h1>{title}</h1>
      </CardTitle>
      <CardDescription>{children}</CardDescription>
    </CardHeader>
  )
}

const problems: Record<string, { title: string; text: string }> = {
  unknown_application: {
    title: "This app is not known here",
    text: "It may have been removed, or its client ID is wrong. Ask whoever runs the app.",
  },
  application_off: {
    title: "Signing in to this app is off",
    text: "An administrator turned it off. Ask whoever runs the app.",
  },
  return_address: {
    title: "This app is not set up correctly",
    text: "It asked to send you back to an address that is not registered for it, so nothing was sent there. Ask whoever runs the app to add its return address.",
  },
}

/** A request that has no application to go back to; shown signed in or not. */
export function SignInProblem({ problem }: { problem: string }) {
  const known = problems[problem] ?? { title: "You cannot sign in to this app", text: "Go back to the app and start again." }
  return (
    <Page>
      <Message title={known.title}>{known.text}</Message>
    </Page>
  )
}

const notARequest = "This link does not lead to an app's sign-in. Go back to the app and start again."

/** After signing in, resume the application's request on the API. */
function Continue({ url }: { url: string }) {
  const allowed = isAuthorizeUrl(url, apiBaseUrl)
  useEffect(() => {
    if (allowed) window.location.assign(url)
  }, [allowed, url])
  return <Message title="Signing you in">{allowed ? "Taking you back to the app…" : notARequest}</Message>
}

/** The application wants the person to have signed in just now; the rest of their session stays. */
function ProveAgain({ url }: { url: string }) {
  const allowed = isAuthorizeUrl(url, apiBaseUrl)
  const security = useQuery({ queryKey: ["me", "security"], queryFn: () => api.security(), enabled: allowed, retry: false })
  const [done, setDone] = useState(false)
  if (!allowed) return <Message title="Confirm it's you">{notARequest}</Message>
  if (done) return <Message title="Signing you in">Taking you back to the app…</Message>
  const passkeys = security.data?.passkeys
  return (
    <>
      <Message title="Confirm it's you">The app you are signing in to asks you to confirm who you are first.</Message>
      <ConfirmIdentityForm
        apiClient={api}
        passkey={Boolean(passkeys?.available && passkeys.items.some((passkey) => passkey.usable_here))}
        onConfirmed={() => {
          setDone(true)
          window.location.assign(url)
        }}
        layout={(field, buttons) => (
          <>
            <CardContent>{field}</CardContent>
            <CardFooter className="flex justify-end gap-2">{buttons}</CardFooter>
          </>
        )}
      />
    </>
  )
}

function Consent({ onOtherAccount }: { onOtherAccount: (url: string) => Promise<void> }) {
  const pending = useQuery({
    queryKey: ["sign-in-authorization"],
    queryFn: () => api.currentSignInAuthorization(),
    retry: false,
    refetchOnWindowFocus: false,
  })
  if (pending.isPending)
    return (
      <CardContent className="flex flex-col gap-3 py-6" aria-label="Loading the sign-in">
        <Skeleton className="h-8 w-56" />
        <Skeleton className="h-24 w-full" />
      </CardContent>
    )
  if (isGone(pending.error)) return <NothingWaiting />
  if (pending.error)
    return (
      <CardContent className="py-6">
        <RequestError error={pending.error} />
      </CardContent>
    )
  return <Decision request={pending.data} onOtherAccount={onOtherAccount} />
}

function isGone(error: unknown) {
  return error instanceof ApiError && [404, 409].includes(error.status)
}

function NothingWaiting() {
  return <Message title="No sign-in is waiting">It has expired, was answered, or was replaced by a newer one. Start again from the app.</Message>
}

function Decision({ request, onOtherAccount }: { request: SignInAuthorization; onOtherAccount: (url: string) => Promise<void> }) {
  const session = useQuery({ queryKey: ["session"], queryFn: () => api.me(), staleTime: 60000 })
  const { application, refusal } = request
  const [leaving, setLeaving] = useState<"approve" | "deny" | "other" | null>(null)
  const answer = useMutation({
    mutationFn: (choice: "approve" | "deny") => api.answerSignInAuthorization(request.auth_token, choice),
    onSuccess: (data, choice) => {
      setLeaving(choice)
      window.location.assign(data.redirect_to)
    },
  })
  const other = useMutation({
    mutationFn: async () => {
      setLeaving("other")
      await onOtherAccount(request.again_url)
    },
    onError: () => setLeaving(null),
  })
  if (isGone(answer.error)) return <NothingWaiting />
  if (leaving === "approve" || leaving === "deny")
    return <Message title={leaving === "approve" ? "Signing you in" : "Not signed in"}>Taking you back to {application.name}…</Message>
  const busy = answer.isPending || leaving !== null
  const you = session.data
  const account = you && (
    <p className="text-meta text-muted-foreground">
      You are signed in here as <span className="break-all text-foreground">{you.email}</span>.{" "}
      {isAuthorizeUrl(request.again_url, apiBaseUrl) && (
        <Button type="button" variant="link" className="h-auto p-0 text-meta" disabled={busy} onClick={() => other.mutate()}>
          Use another account
        </Button>
      )}
    </p>
  )
  if (refusal !== null)
    return (
      <>
        <Message title={`You cannot sign in to ${application.name}`}>
          {refusal === "application_off"
            ? "An administrator turned signing in to it off."
            : `Only members of ${application.organization ?? "its organization"} can sign in to it, and this account is not one.`}
        </Message>
        <CardContent className="flex flex-col gap-4">
          {account}
          <RequestError error={answer.error ?? other.error} />
        </CardContent>
        <CardFooter className="flex justify-end">
          <Button variant="outline" disabled={busy} onClick={() => answer.mutate("deny")}>
            Back to {application.name}
          </Button>
        </CardFooter>
      </>
    )
  return (
    <>
      <CardHeader>
        <KeyRoundIcon className="mb-2 text-primary" aria-hidden />
        <CardTitle>
          <h1>Sign in to {application.name}</h1>
        </CardTitle>
        <CardDescription className="flex flex-col gap-1">
          <span>{application.organization ? `Added by ${application.organization}` : "Added by this platform"}</span>
          <span className="flex items-center gap-2">
            <CornerDownLeftIcon className="size-4 shrink-0" aria-hidden />
            <span>
              Returns to <strong className="break-all text-foreground">{request.redirect_host}</strong>
            </span>
          </span>
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-5">
        <section aria-labelledby="learns" className="flex flex-col gap-2">
          <h2 id="learns" className="text-heading">
            It will know
          </h2>
          <ul className="flex flex-col gap-2 text-body">
            {request.scopes.includes("profile") && (
              <Learns icon={<UserIcon />}>Your name{you && <Yours>{you.name}</Yours>}</Learns>
            )}
            {request.scopes.includes("email") && (
              <Learns icon={<AtSignIcon />}>Your email address{you && <Yours>{you.email}</Yours>}</Learns>
            )}
            <Learns icon={<KeyRoundIcon />}>That it is you, each time you sign in</Learns>
          </ul>
        </section>
        <p className="flex items-start gap-2 text-meta text-muted-foreground">
          <ShieldCheckIcon className="mt-0.5 size-4 shrink-0" aria-hidden />
          It gets no access to your devices, data or password. You are not asked again next time.
        </p>
        {account}
        <RequestError error={answer.error ?? other.error} />
      </CardContent>
      <CardFooter className="flex justify-end gap-2">
        <Button variant="outline" disabled={busy} onClick={() => answer.mutate("deny")}>
          Cancel
        </Button>
        <Button disabled={busy} onClick={() => answer.mutate("approve")}>
          {answer.isPending ? "Signing in…" : "Sign in"}
        </Button>
      </CardFooter>
    </>
  )
}

function Learns({ icon, children }: { icon: ReactNode; children: ReactNode }) {
  return (
    <li className="flex items-start gap-2 [&>svg]:mt-0.5 [&>svg]:size-4 [&>svg]:shrink-0 [&>svg]:text-muted-foreground">
      {icon}
      <span className="flex min-w-0 flex-col">{children}</span>
    </li>
  )
}

function Yours({ children }: { children: ReactNode }) {
  return <span className="text-meta break-all text-muted-foreground">{children}</span>
}
