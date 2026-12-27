import { useEffect, useState, type ComponentProps } from "react"
import type { DirectoryQuery, Organization } from "@iot-os/api-client"
import { SearchableSelect } from "@iot-os/ui/components/searchable-select"
import { useSearchOptions } from "../hooks/use-search-options"
import { apiClient } from "../lib/api-client"

function loadOrganizations(query: DirectoryQuery) {
  return apiClient.adminOrganizations(query)
}

/** The name of an organization an address or a link names by UUID, wherever it sorts in the directory. */
export function useOrganizationName(uuid: string | undefined): string | undefined {
  const [organization, setOrganization] = useState<Organization>()

  useEffect(() => {
    if (!uuid) return
    let active = true
    // The directory has no read by UUID; the organization's permissions name it.
    apiClient
      .adminOrganizationPermissions(uuid)
      .then((ceiling) => {
        if (active) setOrganization(ceiling.organization)
      })
      .catch(() => {})
    return () => {
      active = false
    }
  }, [uuid])

  return organization && organization.uuid === uuid ? organization.name : undefined
}

type Props = Omit<
  ComponentProps<typeof SearchableSelect>,
  "label" | "options" | "onChange" | "search" | "onSearchChange" | "loading" | "page" | "hasNextPage" | "onPageChange" | "emptyText"
> & {
  /** `name` is the chosen organization's, when the list that offered it has it. */
  onChange: (uuid: string, name?: string) => void
  /** Offers no organization under this name, as filters do. */
  allLabel?: string
}

/** Picks one organization, searching the whole directory: the API pages it. */
export function OrganizationSelect({ allLabel, onChange, ...props }: Props) {
  const organizations = useSearchOptions(loadOrganizations)

  return (
    <SearchableSelect
      label="Organization"
      // A chosen organization whose name is not known yet is still chosen.
      placeholder={props.value ? "Selected organization" : (allLabel ?? "Select an organization")}
      emptyText={organizations.failed ? "Organizations could not be loaded." : "No organization matches."}
      {...props}
      {...organizations.select}
      options={[
        ...(allLabel ? [{ value: "", label: allLabel }] : []),
        ...organizations.items.map((item) => ({ value: item.uuid, label: item.name })),
      ]}
      onChange={(uuid) => onChange(uuid, organizations.items.find((item) => item.uuid === uuid)?.name)}
    />
  )
}
