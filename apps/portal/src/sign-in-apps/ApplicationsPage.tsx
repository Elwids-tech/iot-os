import { useMemo, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { KeyRoundIcon, PlusIcon, ShieldAlertIcon } from "lucide-react"
import type { RegisteredSignInApplication, SignInApplication, SignInRecord } from "@iot-os/api-client"
import { Alert, AlertDescription, AlertTitle } from "@iot-os/ui/components/alert"
import { Button } from "@iot-os/ui/components/button"
import { ChoiceCard } from "@iot-os/ui/components/choice-card"
import { CopyText } from "@iot-os/ui/components/copy-text"
import { DataTable, type DataColumn } from "@iot-os/ui/components/data-table"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { DropdownMenuItem } from "@iot-os/ui/components/dropdown-menu"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { FieldGroup, FieldLegend, FieldSet } from "@iot-os/ui/components/field"
import { TextareaField, ValueField } from "@iot-os/ui/components/form-fields"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { RadioGroup } from "@iot-os/ui/components/radio-group"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@iot-os/ui/components/sheet"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import { CollectionPage } from "@iot-os/ui/templates/collection-page"
import { toast } from "sonner"
import { api } from "../lib/api"
import { Confirm, EditorSheet, LoadError, RequestError, SaveBar, TextField, fieldError } from "../components/forms"
import { DeviceEmpty } from "../devices/shared"
import { useUnsavedContribution } from "../lib/unsaved"
import { useAdministration } from "../members/shared"
import { addressesIn, endedBecause, returnAddressProblem } from "./model"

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
  /** The app in the editor, or "new". */
  const [editing, setEditing] = useState<SignInApplication | "new" | null>(null)
  const [shown, setShown] = useState<{ app: RegisteredSignInApplication; replaced: boolean } | null>(null)
  const [signInsOf, setSignInsOf] = useState<SignInApplication | null>(null)
  const [asking, setAsking] = useState<{ what: "off" | "secret" | "remove"; app: SignInApplication } | null>(null)
  const refresh = () => client.invalidateQueries({ queryKey: ["sign-in-applications", org] })
  const turn = async (app: SignInApplication, enabled: boolean) => {
    await api.changeSignInApplication(org, app.uuid, { revision: app.revision, enabled })
    await refresh()
    toast.success(`${app.name} is ${enabled ? "on" : "off"}`)
  }
  const turnOn = useMutation({ mutationFn: (app: SignInApplication) => turn(app, true), onError: () => void refresh() })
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
          <Button size="sm" disabled={full} title={full ? "The limit of 50 apps is reached" : undefined} onClick={() => setEditing("new")}>
            <PlusIcon data-icon="inline-start" />
            Add app
          </Button>
        }
      >
        <RequestError error={turnOn.error} />
        <DataTable
          id="sign-in-applications"
          label="Sign-in apps"
          noun={["app", "apps"]}
          rows={applications.data}
          rowKey={(app) => app.uuid}
          rowLabel={(app) => app.name}
          columns={columns}
          defaultSort={[{ id: "name", desc: false }]}
          error={applications.error ? <LoadError error={applications.error} what="the apps" onRetry={() => applications.refetch()} /> : undefined}
          rowActions={(app) => (
            <>
              <DropdownMenuItem onSelect={() => setEditing(app)}>Edit</DropdownMenuItem>
              <DropdownMenuItem onSelect={() => setSignInsOf(app)}>Who signed in</DropdownMenuItem>
              {app.confidential && <DropdownMenuItem onSelect={() => setAsking({ what: "secret", app })}>Replace secret</DropdownMenuItem>}
              {app.enabled ? (
                <DropdownMenuItem onSelect={() => setAsking({ what: "off", app })}>Turn off</DropdownMenuItem>
              ) : (
                <DropdownMenuItem onSelect={() => turnOn.mutate(app)}>Turn on</DropdownMenuItem>
              )}
              <DropdownMenuItem variant="destructive" onSelect={() => setAsking({ what: "remove", app })}>
                Remove
              </DropdownMenuItem>
            </>
          )}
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
      {editing && (
        <Editor
          org={org}
          app={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onRefresh={refresh}
          onSaved={(app) => {
            if (editing === "new") setShown({ app, replaced: false })
            else toast.success(`${app.name} saved`)
            setEditing(null)
            void refresh()
          }}
        />
      )}
      <Credentials shown={shown} onClose={() => setShown(null)} />
      <SignIns org={org} app={signInsOf} onClose={() => setSignInsOf(null)} />
      <Confirm
        open={asking?.what === "off"}
        title={`Turn off ${asking?.app.name}?`}
        description="Nobody can sign in to it, and it can no longer keep anyone signed in. Turn it on again and people sign in as before."
        action="Turn off"
        onClose={() => setAsking(null)}
        onRefresh={refresh}
        onConfirm={async () => {
          await turn(asking!.app, false)
          setAsking(null)
        }}
      />
      <Confirm
        open={asking?.what === "secret"}
        title={`Replace the secret of ${asking?.app.name}?`}
        description="The current secret stops working at once. Nobody can sign in until the app has the new one."
        action="Replace secret"
        onClose={() => setAsking(null)}
        onConfirm={async () => {
          const app = await api.replaceSignInSecret(org, asking!.app.uuid)
          setAsking(null)
          setShown({ app, replaced: true })
          void refresh()
        }}
      />
      <Confirm
        open={asking?.what === "remove"}
        title={`Remove ${asking?.app.name}?`}
        description="Nobody can sign in to it, and it can no longer keep anyone signed in. To use it again, add it as a new app."
        action="Remove"
        onClose={() => setAsking(null)}
        onConfirm={async () => {
          const { app } = asking!
          await api.removeSignInApplication(org, app.uuid)
          setAsking(null)
          await refresh()
          toast.success(`${app.name} removed`)
        }}
      />
    </>
  )
}

/** Adds an app, or changes the name and return addresses of one. */
function Editor({
  org,
  app,
  onClose,
  onSaved,
  onRefresh,
}: {
  org: string
  app: SignInApplication | null
  onClose: () => void
  onSaved: (app: RegisteredSignInApplication) => void
  onRefresh: () => Promise<unknown>
}) {
  const before = app?.redirect_uris.join("\n") ?? ""
  const [name, setName] = useState(app?.name ?? "")
  const [kind, setKind] = useState<"server" | "device">("server")
  const [returns, setReturns] = useState(before)
  const [checked, setChecked] = useState(false)
  const addresses = addressesIn(returns)
  const problem = returnAddressProblem(addresses)
  const dirty = name !== (app?.name ?? "") || returns !== before || kind !== "server"
  const save = useMutation({
    mutationFn: (): Promise<RegisteredSignInApplication> =>
      app
        ? api.changeSignInApplication(org, app.uuid, { revision: app.revision, name: name.trim(), redirect_uris: addresses })
        : api.registerSignInApplication(org, { name: name.trim(), confidential: kind === "server", redirect_uris: addresses }),
    onSuccess: onSaved,
    // Somebody else may have changed it: the list, and so the next try, has theirs.
    onError: () => void onRefresh(),
  })
  useUnsavedContribution(dirty || save.isPending)
  const refused = addresses.map((_, index) => fieldError(save.error, `redirect_uris.${index}`)).find(Boolean) ?? fieldError(save.error, "redirect_uris")
  const known = refused ?? fieldError(save.error, "name")
  return (
    <EditorSheet
      title={app ? `Edit ${app.name}` : "Add a sign-in app"}
      description={app ? "People stay signed in to it." : "Members of this organization can sign in to it as soon as it is added."}
      dirty={dirty}
      busy={save.isPending}
      onClose={onClose}
    >
      <form
        className="flex min-h-0 flex-1 flex-col"
        noValidate
        onSubmit={(event) => {
          event.preventDefault()
          setChecked(true)
          if (name.trim() && !problem) save.mutate()
        }}
      >
        <FieldGroup className="flex-1 overflow-y-auto p-6">
          <TextField
            label="Name"
            maxLength={100}
            value={name}
            help="People see it when they sign in."
            error={checked && !name.trim() ? "Enter a name." : fieldError(save.error, "name")}
            onChange={(event) => setName(event.target.value)}
          />
          {!app && (
            <FieldSet>
              <FieldLegend variant="label">Where it runs</FieldLegend>
              <RadioGroup value={kind} onValueChange={(value) => setKind(value as "server" | "device")} className="gap-2">
                <ChoiceCard value="server" title="On a server" description="Most tools, such as Grafana. It gets a secret, which its server keeps." />
                <ChoiceCard value="device" title="In a browser or on a device" description="It cannot keep a secret, so it gets none and must use PKCE." />
              </RadioGroup>
            </FieldSet>
          )}
          <TextareaField
            label="Return addresses"
            rows={3}
            value={returns}
            placeholder="https://grafana.example.com/login/generic_oauth"
            help="One on each line, up to 5, exactly as the app gives them. It may call them redirect or callback URLs."
            error={(checked ? problem : undefined) ?? refused}
            onChange={(event) => setReturns(event.target.value)}
          />
          {app && <ValueField label="Issuer" value={app.issuer} mono copy />}
          {app && <ValueField label="Client ID" value={app.client_id} mono copy />}
          {!known && <RequestError error={save.error} />}
        </FieldGroup>
        <SaveBar dirty={dirty} busy={save.isPending} onCancel={onClose} label={app ? "Save" : "Add app"} />
      </form>
    </EditorSheet>
  )
}

/** Who signed in to an app and when, the latest first. */
function SignIns({ org, app, onClose }: { org: string; app: SignInApplication | null; onClose: () => void }) {
  const [page, setPage] = useState(1)
  const signIns = useQuery({ queryKey: ["sign-in-applications", org, app?.uuid, "sign-ins", page], queryFn: () => api.signInsTo(org, app!.uuid, page), enabled: app !== null })
  const columns: DataColumn<SignInRecord>[] = [
    {
      id: "person",
      header: "Person",
      mobile: "title",
      hideable: false,
      cell: ({ user }) => (
        <span className="flex min-w-0 flex-col">
          <span className="font-medium">{user.name}</span>
          <span className="text-meta break-all text-muted-foreground">{user.email}</span>
        </span>
      ),
    },
    { id: "at", header: "Signed in", hideable: false, cell: (record) => <RelativeTime at={record.signed_in_at} /> },
    {
      id: "ended",
      header: "Ended",
      hideable: false,
      cell: (record) =>
        record.ended_at ? (
          <span className="flex flex-col">
            <RelativeTime at={record.ended_at} />
            {record.ended_reason && <span className="text-meta text-muted-foreground">{endedBecause[record.ended_reason]}</span>}
          </span>
        ) : (
          <span className="text-muted-foreground">No</span>
        ),
    },
  ]
  return (
    <Sheet
      open={app !== null}
      onOpenChange={(open) => {
        if (open) return
        setPage(1)
        onClose()
      }}
    >
      <SheetContent className="flex flex-col gap-0 overflow-y-auto p-0 data-[side=right]:w-full data-[side=right]:sm:max-w-2xl">
        <SheetHeader className="border-b px-6 py-5">
          <SheetTitle>Who signed in to {app?.name}</SheetTitle>
          <SheetDescription>The latest first. A sign-in that ended is kept for 90 days.</SheetDescription>
        </SheetHeader>
        <div className="p-6">
          <DataTable
            id="sign-ins"
            label={`Sign-ins to ${app?.name ?? "the app"}`}
            noun={["sign-in", "sign-ins"]}
            rows={signIns.data?.data}
            rowKey={(record) => `${record.user.id}-${record.signed_in_at}-${record.ended_at}`}
            columns={columns}
            error={signIns.error ? <LoadError error={signIns.error} what="the sign-ins" onRetry={() => signIns.refetch()} /> : undefined}
            empty={<EmptyState inset icon={<KeyRoundIcon />} title="Nobody signed in yet" />}
            pagination={
              signIns.data && signIns.data.meta.last_page > 1
                ? { page, pageSize: 25, total: signIns.data.meta.total, pageCount: signIns.data.meta.last_page, onPageChange: setPage }
                : undefined
            }
          />
        </div>
      </SheetContent>
    </Sheet>
  )
}

/** What to paste into the application. The secret is only ever here, so nothing but Done closes it. */
function Credentials({ shown, onClose }: { shown: { app: RegisteredSignInApplication; replaced: boolean } | null; onClose: () => void }) {
  const app = shown?.app
  return (
    <Dialog open={shown !== null}>
      <DialogContent showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>{shown?.replaced ? `New secret for ${app?.name}` : `${app?.name} is ready`}</DialogTitle>
          <DialogDescription>
            {shown?.replaced ? "Paste it into the app's sign-in settings in place of the old one." : "Paste these into the app's sign-in settings, often called OpenID Connect or OAuth."}
          </DialogDescription>
        </DialogHeader>
        {app && (
          <FieldGroup>
            {!shown?.replaced && <ValueField label="Issuer" value={app.issuer} mono copy help={`Apps that ask for a discovery address take ${app.issuer}/.well-known/openid-configuration`} />}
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
