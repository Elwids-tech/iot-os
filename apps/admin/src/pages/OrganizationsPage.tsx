import { useMemo, useState } from "react"
import type { DirectoryQuery, Organization, PaginatedResponse } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { DataTable, RefLink, type DataColumn } from "@iot-os/ui/components/data-table"
import { DropdownMenuItem, DropdownMenuSeparator } from "@iot-os/ui/components/dropdown-menu"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { CollectionPage } from "@iot-os/ui/templates/collection-page"
import { Building2Icon, PlusIcon } from "lucide-react"
import { Link } from "react-router-dom"
import { ChangeBillingAccountDialog } from "../components/ChangeBillingAccountDialog"
import { DeleteOrganizationDialog } from "../components/DeleteOrganizationDialog"
import { countLabel } from "../components/DirectoryStates"
import { InviteUserDialog } from "../components/InviteUserDialog"
import { OrganizationDialog } from "../components/OrganizationDialog"
import { BuildingWritesDialog } from "../components/BuildingWritesDialog"
import { PrivateRangesDialog } from "../components/PrivateRangesDialog"
import { useDirectoryTable } from "../components/ResourceDirectory"
import { useOrganizationOptions } from "../hooks/use-directory"
import { apiClient } from "../lib/api-client"
import { billingAccountPath } from "./BillingAccountsPage"

function loadOrganizations(query: DirectoryQuery): Promise<PaginatedResponse<Organization>> {
  return apiClient.adminOrganizations(query)
}

export function OrganizationsPage() {
  const { reload, table } = useDirectoryTable(loadOrganizations, { searchPlaceholder: "Name or slug" })
  const [editing, setEditing] = useState<Organization | "new" | null>(null)
  const [inviting, setInviting] = useState<Organization | null>(null)
  const [deleting, setDeleting] = useState<Organization | null>(null)
  const [moving, setMoving] = useState<Organization | null>(null)
  const [ranges, setRanges] = useState<Organization | null>(null)
  const [writes, setWrites] = useState<Organization | null>(null)
  const organizations = useOrganizationOptions()
  const columns = useMemo<DataColumn<Organization>[]>(
    () => [
      {
        id: "organization",
        header: "Organization",
        mobile: "title",
        value: (organization) => organization.name,
        cell: (organization) => <span className="font-medium">{organization.name}</span>,
      },
      {
        id: "slug",
        header: "Slug",
        value: (organization) => organization.slug,
        cell: (organization) => (
          <span className="font-mono text-code text-muted-foreground">{organization.slug}</span>
        ),
      },
      {
        id: "users",
        header: "Users",
        align: "end",
        summary: "sum",
        value: (organization) => organization.users_count ?? 0,
        cell: (organization) => (
          <RefLink
            className="tabular-nums"
            to={`/users?organization=${encodeURIComponent(organization.uuid)}`}
            aria-label={`${countLabel(organization.users_count ?? 0, "member", "members")} of ${organization.name}`}
          >
            {(organization.users_count ?? 0).toLocaleString()}
          </RefLink>
        ),
      },
      {
        id: "billing",
        header: "Billing account",
        value: (organization) => organization.billing_account?.name ?? "",
        cell: (organization) =>
          organization.billing_account ? (
            <RefLink to={billingAccountPath(organization.billing_account.uuid)}>{organization.billing_account.name}</RefLink>
          ) : null,
      },
      {
        id: "devices",
        header: "Devices",
        align: "end",
        summary: "sum",
        value: (organization) => organization.devices_count ?? 0,
        cell: (organization) => (
          <span className="tabular-nums">{(organization.devices_count ?? 0).toLocaleString()}</span>
        ),
      },
    ],
    [],
  )

  return (
    <CollectionPage
      title="Organizations"
      actions={
        <Button size="sm" onClick={() => setEditing("new")}>
          <PlusIcon data-icon="inline-start" />
          New organization
        </Button>
      }
    >
      <DataTable
        id="admin-organizations"
        label="Organizations"
        noun={["organization", "organizations"]}
        rowKey={(organization) => organization.uuid}
        rowLabel={(organization) => organization.name}
        columns={columns}
        {...table}
        rowActions={(organization) => (
          <>
            <DropdownMenuItem onSelect={() => setEditing(organization)}>Edit organization</DropdownMenuItem>
            <DropdownMenuItem asChild>
              <Link to={`/organizations/${encodeURIComponent(organization.uuid)}/permissions`}>
                Available permissions
              </Link>
            </DropdownMenuItem>
            <DropdownMenuItem asChild>
              <Link to={`/organizations/${encodeURIComponent(organization.uuid)}/streams`}>Telemetry streams</Link>
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={() => setRanges(organization)}>Private network ranges</DropdownMenuItem>
            <DropdownMenuItem onSelect={() => setWrites(organization)}>Writing to buildings</DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem asChild>
              <Link to={`/roles?organization=${encodeURIComponent(organization.uuid)}`}>Roles</Link>
            </DropdownMenuItem>
            <DropdownMenuItem asChild>
              <Link to={`/roles/new?organization=${encodeURIComponent(organization.uuid)}`}>New role</Link>
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={() => setInviting(organization)}>Invite user</DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem onSelect={() => setMoving(organization)}>Change billing account</DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem variant="destructive" onSelect={() => setDeleting(organization)}>
              Delete organization
            </DropdownMenuItem>
          </>
        )}
        empty={
          <EmptyState
            inset
            icon={<Building2Icon />}
            title="No organizations yet"
            description="Create an organization to give a customer its own workspace."
          />
        }
      />
      <OrganizationDialog organization={editing} onClose={() => setEditing(null)} onSaved={reload} />
      <InviteUserDialog
        organizations={organizations}
        initialOrganization={inviting ?? undefined}
        open={inviting !== null}
        onOpenChange={(open) => {
          if (!open) setInviting(null)
        }}
        onInvited={() => undefined}
      />
      <DeleteOrganizationDialog organization={deleting} onClose={() => setDeleting(null)} onDeleted={reload} />
      <ChangeBillingAccountDialog organization={moving} onClose={() => setMoving(null)} onMoved={reload} />
      <PrivateRangesDialog organization={ranges} onClose={() => setRanges(null)} />
      <BuildingWritesDialog organization={writes} onClose={() => setWrites(null)} />
    </CollectionPage>
  )
}
