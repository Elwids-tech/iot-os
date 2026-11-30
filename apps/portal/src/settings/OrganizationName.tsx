import { useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import type { AuthenticatedUser } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Panel, PanelContent, PanelDescription, PanelHeader, PanelTitle } from "@iot-os/ui/components/panel"
import { toast } from "sonner"
import { api } from "../lib/api"
import { TextField, errorMessage } from "../components/forms"
import { useAdministration } from "../members/shared"

/**
 * The organization's name. People who may update the organization rename it; everyone
 * else sees it. Its address in links (the slug) stays the same.
 */
export function OrganizationNamePanel() {
  const { org, organization } = useAdministration()
  if (!organization) return null
  // Keyed by the saved name so the field resets when it changes elsewhere.
  return (
    <NameForm
      key={organization.name}
      org={org}
      saved={organization.name}
      editable={Boolean(organization.capabilities?.manage_administration)}
    />
  )
}

function NameForm({ org, saved, editable }: { org: string; saved: string; editable: boolean }) {
  const client = useQueryClient()
  const [name, setName] = useState(saved)
  const rename = useMutation({
    mutationFn: (value: string) => api.renameOrganization(org, value),
    onSuccess: (renamed) => {
      // The sidebar and organization switcher read the session: show the new name at once.
      client.setQueryData<AuthenticatedUser>(["session"], (session) =>
        session && {
          ...session,
          organizations: session.organizations.map((item) => (item.uuid === renamed.uuid ? { ...item, name: renamed.name } : item)),
        },
      )
      void client.invalidateQueries({ queryKey: ["session"] })
      toast.success("Organization renamed")
    },
  })
  const trimmed = name.trim()
  const unchanged = trimmed === saved
  return (
    <Panel aria-labelledby="organization-name">
      <PanelHeader>
        <PanelTitle id="organization-name">Name</PanelTitle>
        <PanelDescription>Shown to members in the sidebar, in emails and to people you invite.</PanelDescription>
      </PanelHeader>
      <PanelContent>
        <form
          className="flex flex-col gap-3"
          onSubmit={(event) => {
            event.preventDefault()
            if (!unchanged && trimmed) rename.mutate(trimmed)
          }}
        >
          <TextField
            label="Organization name"
            value={name}
            maxLength={255}
            required
            disabled={!editable || rename.isPending}
            onChange={(event) => setName(event.target.value)}
            error={rename.error ? errorMessage(rename.error) : trimmed === "" ? "Enter a name." : undefined}
            help={editable ? undefined : "Only people who may manage the organization can rename it."}
          />
          {editable && (
            <div className="flex gap-2">
              <Button type="submit" disabled={unchanged || !trimmed || rename.isPending}>
                {rename.isPending ? "Saving…" : "Save name"}
              </Button>
              {!unchanged && (
                <Button type="button" variant="ghost" disabled={rename.isPending} onClick={() => setName(saved)}>
                  Cancel
                </Button>
              )}
            </div>
          )}
        </form>
      </PanelContent>
    </Panel>
  )
}
