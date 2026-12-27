import { useMemo, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { KeyRoundIcon, PlusIcon, ShieldAlertIcon } from "lucide-react"
import type { RegisteredSignInApplication, SignInApplication } from "@iot-os/api-client"
import { Alert, AlertDescription, AlertTitle } from "@iot-os/ui/components/alert"
import { Button } from "@iot-os/ui/components/button"
import { ChoiceCard } from "@iot-os/ui/components/choice-card"
import { CopyText } from "@iot-os/ui/components/copy-text"
import { DataTable, type DataColumn } from "@iot-os/ui/components/data-table"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { FieldGroup, FieldLegend, FieldSet } from "@iot-os/ui/components/field"
import { TextareaField, ValueField } from "@iot-os/ui/components/form-fields"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { RadioGroup } from "@iot-os/ui/components/radio-group"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import { CollectionPage } from "@iot-os/ui/templates/collection-page"
import { api } from "../lib/api"
import { EditorSheet, LoadError, RequestError, SaveBar, TextField, fieldError } from "../components/forms"
import { DeviceEmpty } from "../devices/shared"
import { useUnsavedContribution } from "../lib/unsaved"
import { useAdministration } from "../members/shared"
import { addressesIn, returnAddressProblem } from "./model"

/** Settings, Sign-in apps: applications this organization's members sign in to (spec 052). */
export function SignInApplications() {
  const { org, organization, session } = useAdministration()
  if (session.isPending) return <Skeleton className="h-64 w-full" />
  if (!organization?.capabilities?.sign_in_apps?.manage)
    return (
      <DeviceEmpty
        title="Sign-in apps unavailable"
        description="You need permission to manage sign-in apps in this organization."
      />
    )
  return <Directory key={org} org={org} organization={organization.name} />
}

function Directory({ org, organization }: { org: string; organization: string }) {
  const client = useQueryClient()
  const applications = useQuery({ queryKey: ["sign-in-applications", org], queryFn: () => api.signInApplications(org) })
  const [creating, setCreating] = useState(false)
  const [registered, setRegistered] = useState<RegisteredSignInApplication | null>(null)
  const full = (applications.data?.length ?? 0) >= 50
  const columns = useMemo<DataColumn<SignInApplication>[]>(
    () => [
      {
        id: "name",
        header: "App",
        mobile: "title",
        sortable: true,
        value: (app) => app.name,
        cell: (app) => <span className="font-medium">{app.name}</span>,
      },
      {
        id: "status",
        header: "Status",
        mobile: "badge",
        value: (app) => (app.enabled ? "On" : "Off"),
        cell: (app) => (app.enabled ? <StatusMark tone="good">On</StatusMark> : <StatusMark tone="muted">Off</StatusMark>),
      },
      {
        id: "returns",
        header: "Returns to",
        value: (app) => app.redirect_uris.join(" "),
        cell: (app) => (
          <span className="flex min-w-0 flex-col text-muted-foreground">
            {app.redirect_uris.map((address) => (
              <span key={address} className="break-all">
                {address}
              </span>
            ))}
          </span>
        ),
      },
      {
        id: "client",
        header: "Client ID",
        value: (app) => app.client_id,
        cell: (app) => <CopyText value={app.client_id} label="client ID" mono />,
      },
      {
        id: "created",
        header: "Added",
        sortable: true,
        value: (app) => app.created_at,
        cell: (app) => <RelativeTime at={app.created_at} />,
      },
    ],
    [],
  )
  return (
    <>
      <CollectionPage
        embedded
        title="Sign-in apps"
        description={`Members of ${organization} can sign in to these with their account here. An app learns who they are, and gets no access to devices or data.`}
        actions={
          <Button size="sm" disabled={full} title={full ? "The limit of 50 apps is reached" : undefined} onClick={() => setCreating(true)}>
            <PlusIcon data-icon="inline-start" />
            Add app
          </Button>
        }
      >
        <DataTable
          id="sign-in-applications"
          label="Sign-in apps"
          noun={["app", "apps"]}
          rows={applications.data}
          rowKey={(app) => app.uuid}
          columns={columns}
          defaultSort={[{ id: "name", desc: false }]}
          error={applications.error ? <LoadError error={applications.error} what="the apps" onRetry={() => applications.refetch()} /> : undefined}
          empty={
            <EmptyState
              inset
              icon={<KeyRoundIcon />}
              title="No sign-in apps yet"
              description="Add a tool your team uses, such as a wiki or a dashboard server, and members sign in to it without another password."
            />
          }
        />
      </CollectionPage>
      {creating && (
        <Register
          org={org}
          onClose={() => setCreating(false)}
          onRegistered={(app) => {
            setCreating(false)
            setRegistered(app)
            void client.invalidateQueries({ queryKey: ["sign-in-applications", org] })
          }}
        />
      )}
      <Registered app={registered} onClose={() => setRegistered(null)} />
    </>
  )
}

function Register({ org, onClose, onRegistered }: { org: string; onClose: () => void; onRegistered: (app: RegisteredSignInApplication) => void }) {
  const [name, setName] = useState("")
  const [kind, setKind] = useState<"server" | "device">("server")
  const [returns, setReturns] = useState("")
  const [checked, setChecked] = useState(false)
  const addresses = addressesIn(returns)
  const problem = returnAddressProblem(addresses)
  const dirty = name !== "" || returns !== "" || kind !== "server"
  const register = useMutation({
    mutationFn: () => api.registerSignInApplication(org, { name: name.trim(), confidential: kind === "server", redirect_uris: addresses }),
    onSuccess: onRegistered,
  })
  useUnsavedContribution(dirty || register.isPending)
  const refused = addresses.map((_, index) => fieldError(register.error, `redirect_uris.${index}`)).find(Boolean) ?? fieldError(register.error, "redirect_uris")
  const known = refused ?? fieldError(register.error, "name")
  return (
    <EditorSheet title="Add a sign-in app" description="Members of this organization can sign in to it as soon as it is added." dirty={dirty} busy={register.isPending} onClose={onClose}>
      <form
        className="flex min-h-0 flex-1 flex-col"
        noValidate
        onSubmit={(event) => {
          event.preventDefault()
          setChecked(true)
          if (name.trim() && !problem) register.mutate()
        }}
      >
        <FieldGroup className="flex-1 overflow-y-auto p-6">
          <TextField
            label="Name"
            maxLength={100}
            value={name}
            help="People see it when they sign in."
            error={checked && !name.trim() ? "Enter a name." : fieldError(register.error, "name")}
            onChange={(event) => setName(event.target.value)}
          />
          <FieldSet>
            <FieldLegend variant="label">Where it runs</FieldLegend>
            <RadioGroup value={kind} onValueChange={(value) => setKind(value as "server" | "device")} className="gap-2">
              <ChoiceCard value="server" title="On a server" description="Most tools, such as Grafana. It gets a secret, which its server keeps." />
              <ChoiceCard value="device" title="In a browser or on a device" description="It cannot keep a secret, so it gets none and must use PKCE." />
            </RadioGroup>
          </FieldSet>
          <TextareaField
            label="Return addresses"
            rows={3}
            value={returns}
            placeholder="https://grafana.example.com/login/generic_oauth"
            help="One on each line, up to 5, exactly as the app gives them. It may call them redirect or callback URLs."
            error={(checked ? problem : undefined) ?? refused}
            onChange={(event) => setReturns(event.target.value)}
          />
          {!known && <RequestError error={register.error} />}
        </FieldGroup>
        <SaveBar dirty={dirty} busy={register.isPending} onCancel={onClose} label="Add app" />
      </form>
    </EditorSheet>
  )
}

/** What to paste into the application. The secret is only ever here, so nothing but Done closes it. */
function Registered({ app, onClose }: { app: RegisteredSignInApplication | null; onClose: () => void }) {
  return (
    <Dialog open={app !== null}>
      <DialogContent showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>{app?.name} is ready</DialogTitle>
          <DialogDescription>Paste these into the app's sign-in settings, often called OpenID Connect or OAuth.</DialogDescription>
        </DialogHeader>
        {app && (
          <FieldGroup>
            <ValueField label="Issuer" value={app.issuer} mono copy help={`Apps that ask for a discovery address take ${app.issuer}/.well-known/openid-configuration`} />
            <ValueField label="Client ID" value={app.client_id} mono copy />
            {app.client_secret ? (
              <>
                <ValueField label="Client secret" value={app.client_secret} mono copy />
                <Alert>
                  <ShieldAlertIcon />
                  <AlertTitle>Copy the secret now</AlertTitle>
                  <AlertDescription>It is not shown again.</AlertDescription>
                </Alert>
              </>
            ) : (
              <p className="text-body text-muted-foreground">It has no secret. The app must use PKCE with S256.</p>
            )}
          </FieldGroup>
        )}
        <DialogFooter>
          <Button onClick={onClose}>Done</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
