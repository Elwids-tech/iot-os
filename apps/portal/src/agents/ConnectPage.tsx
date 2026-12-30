import { useEffect, useMemo, useState } from "react"
import { Link, useSearchParams } from "react-router-dom"
import { useMutation, useQuery } from "@tanstack/react-query"
import { AppWindowIcon, BotIcon, CornerDownLeftIcon, InfoIcon, ShieldAlertIcon } from "lucide-react"
import { ApiError, type AgentAccessLevel, type AgentAuthorization } from "@iot-os/api-client"
import { Alert, AlertDescription, AlertTitle } from "@iot-os/ui/components/alert"
import { Badge } from "@iot-os/ui/components/badge"
import { Button } from "@iot-os/ui/components/button"
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@iot-os/ui/components/card"
import { ChoiceCard } from "@iot-os/ui/components/choice-card"
import { FieldLegend, FieldSet } from "@iot-os/ui/components/field"
import { RadioGroup } from "@iot-os/ui/components/radio-group"
import { SearchableSelect } from "@iot-os/ui/components/searchable-select"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { RequestError } from "../components/forms"
import { api, apiBaseUrl } from "../lib/api"
import { isAuthorizeUrl } from "./model"

/**
 * /connect: an AI agent, or a partner application (ADR-033), asked to act for the
 * signed-in person. Signed-out people see the portal's sign-in first (Session) and come
 * back here.
 */
export default function ConnectPage() {
  const [params] = useSearchParams()
  const returnTo = params.get("return")
  return (
    <main className="flex min-h-svh items-center justify-center p-5">
      <Card className="w-full max-w-lg">{returnTo === null ? <Consent /> : <ReturnToAgent url={returnTo} />}</Card>
    </main>
  )
}

/** After sign-in, resume the agent's authorize request on the API. */
function ReturnToAgent({ url }: { url: string }) {
  const allowed = isAuthorizeUrl(url, apiBaseUrl)
  useEffect(() => {
    if (allowed) window.location.assign(url)
  }, [allowed, url])
  return (
    <CardHeader>
      <CardTitle>
        <h1>Connect an AI agent</h1>
      </CardTitle>
      <CardDescription>
        {allowed ? "Continuing your agent's connection request…" : "This link does not lead to an agent connection request. Start again from your agent."}
      </CardDescription>
    </CardHeader>
  )
}

function Consent() {
  const pending = useQuery({
    queryKey: ["agent-authorization"],
    queryFn: () => api.currentAgentAuthorization(),
    retry: false,
    refetchOnWindowFocus: false,
  })
  if (pending.isPending)
    return (
      <CardContent className="flex flex-col gap-3 py-6" aria-label="Loading the connection request">
        <Skeleton className="h-8 w-56" />
        <Skeleton className="h-24 w-full" />
      </CardContent>
    )
  if (pending.error instanceof ApiError && [404, 409].includes(pending.error.status)) return <NothingPending />
  if (pending.error)
    return (
      <CardContent className="py-6">
        <RequestError error={pending.error} />
      </CardContent>
    )
  return <Decision request={pending.data} />
}

function NothingPending() {
  return (
    <CardHeader>
      <CardTitle>
        <h1>No connection is waiting</h1>
      </CardTitle>
      <CardDescription>
        This connection request has expired, was answered, or was replaced by a newer one. Start again from your agent.
      </CardDescription>
    </CardHeader>
  )
}

const levels: Record<AgentAccessLevel, { title: string; description: string }> = {
  read: { title: "Read", description: "Investigate devices, readings, alerts and dashboards." },
  draft: { title: "Read and drafts", description: "Also builds and edits dashboards for you. New ones stay private to you until you share them. Prepares device profiles, data sources, automations and thresholds, which are saved only when you approve them." },
  operate: {
    title: "Operate",
    description: "Send commands and acknowledge alerts as you, for the devices the application was granted.",
  },
}

/** What "No agent connection is waiting" answers; any other 404 from approve-all means this build connects one organization. */
const nothingWaiting = "No agent connection is waiting for approval."

function Decision({ request }: { request: AgentAuthorization }) {
  const available = request.organizations.filter((organization) => organization.available)
  const unavailable = request.organizations.filter((organization) => !organization.available)
  const session = useQuery({ queryKey: ["session"], queryFn: () => api.me(), staleTime: 60000 })
  const superAdmin = session.data?.is_super_admin === true
  // Spec 044: an agent may work in every organization the person can open. A partner
  // application acts in its own organization only.
  const [scope, setScope] = useState<"all" | "one">(request.application || available.length <= 1 ? "one" : "all")
  const [allUnavailable, setAllUnavailable] = useState(false)
  const [organization, setOrganization] = useState(available.length === 1 ? available[0].uuid : "")
  const [search, setSearch] = useState("")
  const [level, setLevel] = useState<AgentAccessLevel>(request.access_levels[0] ?? "read")
  // Older payloads omit it: an AI agent.
  const application = request.application ?? null
  // What a partner application also asked to know of the person (spec 052).
  const scopes = request.identity_scopes ?? []
  const learns = scopes.length > 0 && [scopes.includes("profile") && "your name", scopes.includes("email") && "your email address", "your account's ID here"].filter(Boolean).join(", ").replace(/, ([^,]*)$/, " and $1")
  const [done, setDone] = useState<"approved" | "denied" | null>(null)
  const options = useMemo(
    () =>
      available
        .filter((item) => item.name.toLowerCase().includes(search.toLowerCase()))
        .map((item) => ({ value: item.uuid, label: item.name })),
    [available, search],
  )
  const leave = (redirect: string, outcome: "approved" | "denied") => {
    setDone(outcome)
    window.location.assign(redirect)
  }
  const everywhere = scope === "all" && !request.application && !allUnavailable
  const approve = useMutation({
    mutationFn: () =>
      everywhere
        ? api.approveAgentAuthorizationForAll({ auth_token: request.auth_token, access_level: level === "draft" ? "draft" : "read" })
        : api.approveAgentAuthorization({ auth_token: request.auth_token, organization_uuid: organization, access_level: level }),
    onSuccess: (data) => leave(data.redirect_to, "approved"),
    onError: (failure) => {
      // An older platform connects one organization at a time.
      if (everywhere && failure instanceof ApiError && failure.status === 404 && (failure.payload as { message?: string } | null)?.message !== nothingWaiting) {
        setAllUnavailable(true)
        setScope("one")
      }
    },
  })
  const deny = useMutation({
    mutationFn: () => api.denyAgentAuthorization(request.auth_token),
    onSuccess: (data) => leave(data.redirect_to, "denied"),
  })
  const error = allUnavailable && approve.error instanceof ApiError && approve.error.status === 404 ? deny.error : (approve.error ?? deny.error)
  if (error instanceof ApiError && [404, 409].includes(error.status)) return <NothingPending />
  if (done)
    return (
      <CardHeader>
        <CardTitle>
          <h1>{done === "approved" ? "Connected" : "Connection refused"}</h1>
        </CardTitle>
        <CardDescription>
          Returning to {application ? application.name : "your agent"} at {request.redirect_host}…
        </CardDescription>
      </CardHeader>
    )
  const busy = approve.isPending || deny.isPending
  return (
    <>
      <CardHeader>
        {application ? <AppWindowIcon className="mb-2 text-primary" aria-hidden /> : <BotIcon className="mb-2 text-primary" aria-hidden />}
        <CardTitle>
          <h1>{application ? "Let an application act for you" : "Connect an AI agent"}</h1>
        </CardTitle>
        <CardDescription className="flex flex-wrap items-center gap-2">
          <CornerDownLeftIcon className="size-4" aria-hidden />
          <span>
            Returns to <strong className="text-foreground">{request.redirect_host}</strong>
          </span>
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-5">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-heading">{request.client.name}</span>
          {request.client.self_declared ? (
            <Badge variant="secondary">Self-declared name</Badge>
          ) : (
            <Badge variant="secondary">Application of {request.organizations[0]?.name ?? "an organization"}</Badge>
          )}
        </div>
        {application ? (
          <Alert>
            <ShieldAlertIcon />
            <AlertTitle>It acts as you</AlertTitle>
            <AlertDescription>
              Approve only if you just started this from {application.name}. It can send commands to the devices it was
              granted and acknowledge their alerts, with your permissions, and the activity log names you, through{" "}
              {application.name}. You can disconnect it at any time under Settings → AI apps.
              {learns && <span className="mt-2 block">It also learns who you are: {learns}.</span>}
            </AlertDescription>
          </Alert>
        ) : (
          <Alert>
            <ShieldAlertIcon />
            <AlertTitle>The agent acts with your permissions</AlertTitle>
            <AlertDescription>
              Approve only if you just started this from your agent. It can never publish, activate, deploy, send device
              commands or delete, and it never sees passwords or device credentials.
            </AlertDescription>
          </Alert>
        )}
        {available.length === 0 ? (
          <Alert variant="destructive">
            <AlertTitle>{application ? "You cannot connect it now" : "No organization allows agents yet"}</AlertTitle>
            <AlertDescription>
              {application
                ? unavailable[0]?.reason === "no_permission"
                  ? `You may not command devices in ${unavailable[0].name}, so ${application.name} cannot act for you there.`
                  : "An organization administrator switches applications acting for a person on under Settings → AI apps."
                : "An organization administrator switches agent access on under Settings → AI apps."}
            </AlertDescription>
          </Alert>
        ) : (
          <>
            {!application && (
              <FieldSet>
                <FieldLegend variant="label">Where it works</FieldLegend>
                <RadioGroup value={scope} onValueChange={(value) => setScope(value as "all" | "one")} className="gap-2">
                  <ChoiceCard
                    value="all"
                    disabled={allUnavailable}
                    title={superAdmin ? "Every organization" : "All my organizations"}
                    description={
                      allUnavailable
                        ? "This platform connects one organization at a time."
                        : superAdmin
                          ? "Every organization on the platform that allows agents, now and later. It names the organization in each request."
                          : "Every organization you belong to that allows agents, now and later. It names the organization in each request."
                    }
                  />
                  <ChoiceCard value="one" title="One organization" description="The agent works in the organization you choose only." />
                </RadioGroup>
              </FieldSet>
            )}
            {everywhere ? (
              <div className="flex flex-col gap-1 text-meta text-muted-foreground">
                <span>It can work in these now:</span>
                <ul className="flex flex-col gap-1">
                  {available.map((item) => (
                    <li key={item.uuid} className="text-foreground">
                      {item.name}
                    </li>
                  ))}
                </ul>
              </div>
            ) : (
              <SearchableSelect
                label="Organization"
                value={organization}
                selectedLabel={available.find((item) => item.uuid === organization)?.name}
                options={options}
                search={search}
                onSearchChange={setSearch}
                onChange={setOrganization}
                placeholder="Choose an organization"
                help={application ? "The application works in this organization only." : "The agent works in this organization only."}
              />
            )}
            {everywhere && superAdmin && (
              <Alert>
                <ShieldAlertIcon />
                <AlertTitle>Every customer's organization</AlertTitle>
                <AlertDescription>
                  As a super administrator, the agent can read every organization that switched agent access on, including
                  ones you are not a member of. Each organization's administrators see its calls there and can stop it.
                </AlertDescription>
              </Alert>
            )}
          </>
        )}
        {unavailable.length > 0 && !application && (
          <div className="flex flex-col gap-1 text-meta text-muted-foreground">
            <span>Agent access is off in:</span>
            <ul className="flex flex-col gap-1">
              {unavailable.map((item) => (
                <li key={item.uuid}>
                  {item.name}
                  {item.can_manage && (
                    <>
                      {" · "}
                      <Link className="text-primary underline underline-offset-4" to={`/organizations/${item.uuid}/settings/ai-apps`}>
                        Switch it on
                      </Link>
                    </>
                  )}
                </li>
              ))}
            </ul>
          </div>
        )}
        <FieldSet>
          <FieldLegend variant="label">Access</FieldLegend>
          <RadioGroup value={level} onValueChange={(value) => setLevel(value as AgentAccessLevel)} className="gap-2">
            {request.access_levels.map((value) => (
              <ChoiceCard key={value} value={value} title={levels[value].title} description={levels[value].description} />
            ))}
          </RadioGroup>
        </FieldSet>
        {!application && (
          <Alert>
            <InfoIcon />
            <AlertTitle>Where the data goes</AlertTitle>
            <AlertDescription>
              What the agent reads, such as readings, alerts, dashboards and reports, goes to your own AI provider. This platform
              neither chose that provider nor controls what it does with the data.
            </AlertDescription>
          </Alert>
        )}
        <RequestError error={error} />
      </CardContent>
      <CardFooter className="flex justify-end gap-2">
        <Button variant="outline" disabled={busy} onClick={() => deny.mutate()}>
          Deny
        </Button>
        <Button disabled={busy || (!everywhere && organization === "")} onClick={() => approve.mutate()}>
          {approve.isPending ? "Connecting…" : "Approve"}
        </Button>
      </CardFooter>
    </>
  )
}
