import { useCallback, useMemo, useState } from "react"
import { ApiError, type AuthenticatedUser, type DirectoryQuery, type PlatformSignInApplication, type RegisteredSignInApplication } from "@iot-os/api-client"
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
import { CopyText } from "@iot-os/ui/components/copy-text"
import { DataTable, type DataColumn } from "@iot-os/ui/components/data-table"
import { DropdownMenuItem } from "@iot-os/ui/components/dropdown-menu"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { SignInCredentials } from "@iot-os/ui/components/sign-in-credentials"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import { CollectionPage } from "@iot-os/ui/templates/collection-page"
import { AppWindowIcon, PlusIcon } from "lucide-react"
import { toast } from "sonner"
import { useDirectoryTable } from "../components/ResourceDirectory"
import { SignInAppDialog } from "../components/SignInAppDialog"
import { apiClient } from "../lib/api-client"
import { errorMessage } from "../lib/errors"

type Asking = { what: "off" | "secret" | "remove"; app: PlatformSignInApplication }

/** What each question says before it is done. */
const questions: Record<Asking["what"], { title: (app: PlatformSignInApplication) => string; description: (app: PlatformSignInApplication) => string; action: string }> = {
  off: {
    title: (app) => `Turn off ${app.name}?`,
    description: (app) =>
      app.organization
        ? `Nobody can sign in to it, and it can no longer keep anyone signed in. ${app.organization.name} cannot turn it on again; you can.`
        : "Nobody can sign in to it, and it can no longer keep anyone signed in. Turn it on again and people sign in as before.",
    action: "Turn off",
  },
  secret: {
    title: (app) => `Replace the secret of ${app.name}?`,
    description: () => "The current secret stops working at once. Nobody can sign in until the app has the new one.",
    action: "Replace secret",
  },
  remove: {
    title: (app) => `Remove ${app.name}?`,
    description: () => "Nobody can sign in to it, and it can no longer keep anyone signed in. To use it again, add it as a new app.",
    action: "Remove",
  },
}

/**
 * The platform's own sign-in apps, open to every account, and every organization's, which
 * can only be turned off here (spec 052 US3).
 */
export function SignInApplicationsPage({ user }: { user: AuthenticatedUser }) {
  const load = useCallback((query: DirectoryQuery) => apiClient.adminSignInApplications(query), [])
  const { reload, table } = useDirectoryTable(load, { searchPlaceholder: "App or organization" })
  /** The app in the dialog, or "new". */
  const [editing, setEditing] = useState<PlatformSignInApplication | "new" | null>(null)
  const [shown, setShown] = useState<{ app: RegisteredSignInApplication; replaced: boolean } | null>(null)
  const [asking, setAsking] = useState<Asking | null>(null)
  const [busy, setBusy] = useState(false)

  async function run(change: () => Promise<unknown>) {
    setBusy(true)
    try {
      await change()
      setAsking(null)
    } catch (error) {
      toast.error(errorMessage(error))
      // Somebody else changed or removed it: ask again about what is there now.
      if (error instanceof ApiError && [404, 409].includes(error.status)) setAsking(null)
    } finally {
      setBusy(false)
      void reload()
    }
  }
  const turn = (app: PlatformSignInApplication, enabled: boolean) =>
    run(async () => {
      await apiClient.changeSignInApplication(null, app.uuid, { revision: app.revision, enabled })
      toast.success(`${app.name} is ${enabled ? "on" : "off"}`)
    })
  const confirmed = ({ what, app }: Asking) => {
    if (what === "off") return turn(app, false)
    if (what === "secret") return run(async () => setShown({ app: await apiClient.replaceSignInSecret(null, app.uuid), replaced: true }))
    return run(async () => {
      await apiClient.removeSignInApplication(null, app.uuid)
      toast.success(`${app.name} removed`)
    })
  }

  const columns = useMemo<DataColumn<PlatformSignInApplication>[]>(
    () => [
      { id: "name", header: "App", mobile: "title", value: (app) => app.name, cell: (app) => <span className="font-medium">{app.name}</span> },
      {
        id: "status",
        header: "Status",
        mobile: "badge",
        value: (app) => (app.enabled ? "On" : "Off"),
        cell: (app) =>
          app.enabled ? (
            <span className="flex flex-col">
              <StatusMark tone="good">On</StatusMark>
              {app.sign_out_notice_failure && <span className="text-meta text-destructive">Sign-out notice failed</span>}
            </span>
          ) : (
            <StatusMark tone="muted">{!app.organization ? "Off" : app.stopped_by_platform ? "Off, by the platform" : "Off, by the organization"}</StatusMark>
          ),
      },
      {
        id: "for",
        header: "Who can sign in",
        value: (app) => app.organization?.name ?? "Everyone",
        cell: (app) =>
          app.organization ? (
            <span>Members of {app.organization.name}</span>
          ) : (
            <span className="flex flex-col">
              Everyone with an account
              {app.trusted && <span className="text-meta text-muted-foreground">Signed in without asking</span>}
            </span>
          ),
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
      { id: "client", header: "Client ID", value: (app) => app.client_id, cell: (app) => <CopyText value={app.client_id} label="client ID" mono /> },
      { id: "created", header: "Added", value: (app) => app.created_at, cell: (app) => <RelativeTime at={app.created_at} /> },
    ],
    [],
  )

  /** Whether this administrator may change it: an organization's is its own, a trusted one a super administrator's. */
  const changes = (app: PlatformSignInApplication) => !app.organization && (!app.trusted || user.is_super_admin)
  const turnsOff = (app: PlatformSignInApplication) => (app.organization ? !app.stopped_by_platform : app.enabled && changes(app))
  const turnsOn = (app: PlatformSignInApplication) => (app.organization ? app.stopped_by_platform : !app.enabled && changes(app))

  return (
    <CollectionPage
      title="Sign-in apps"
      description="Apps people sign in to with their account here. An app learns who they are, and gets no access to devices or data."
      actions={
        <Button size="sm" onClick={() => setEditing("new")}>
          <PlusIcon data-icon="inline-start" />
          Add app
        </Button>
      }
    >
      <DataTable
        id="admin-sign-in-applications"
        label="Sign-in apps"
        noun={["app", "apps"]}
        rowKey={(app) => app.uuid}
        rowLabel={(app) => app.name}
        columns={columns}
        {...table}
        rowActions={(app) =>
          changes(app) || turnsOff(app) || turnsOn(app) ? (
            <>
              {changes(app) && <DropdownMenuItem onSelect={() => setEditing(app)}>Edit</DropdownMenuItem>}
              {changes(app) && app.confidential && <DropdownMenuItem onSelect={() => setAsking({ what: "secret", app })}>Replace secret</DropdownMenuItem>}
              {turnsOff(app) && <DropdownMenuItem onSelect={() => setAsking({ what: "off", app })}>Turn off</DropdownMenuItem>}
              {turnsOn(app) && (
                <DropdownMenuItem disabled={busy} onSelect={() => void turn(app, true)}>
                  Turn on
                </DropdownMenuItem>
              )}
              {changes(app) && (
                <DropdownMenuItem variant="destructive" onSelect={() => setAsking({ what: "remove", app })}>
                  Remove
                </DropdownMenuItem>
              )}
            </>
          ) : null
        }
        empty={
          <EmptyState
            inset
            icon={<AppWindowIcon />}
            title="No sign-in apps yet"
            description="Add an app of your own, such as a status page or a help desk, and everyone with an account here can sign in to it."
          />
        }
      />
      {editing && (
        <SignInAppDialog
          app={editing === "new" ? null : editing}
          superAdministrator={user.is_super_admin}
          onClose={() => setEditing(null)}
          onStale={() => void reload()}
          onSaved={(app) => {
            if (editing === "new") setShown({ app, replaced: false })
            else toast.success(`${app.name} saved`)
            setEditing(null)
            void reload()
          }}
        />
      )}
      <SignInCredentials shown={shown} onClose={() => setShown(null)} />
      <AlertDialog open={asking !== null} onOpenChange={(open) => !open && !busy && setAsking(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{asking && questions[asking.what].title(asking.app)}</AlertDialogTitle>
            <AlertDialogDescription>{asking && questions[asking.what].description(asking.app)}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
            <Button variant="destructive" disabled={busy} onClick={() => asking && void confirmed(asking)}>
              {asking && questions[asking.what].action}
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </CollectionPage>
  )
}
