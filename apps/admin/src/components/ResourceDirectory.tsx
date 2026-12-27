import { useMemo } from "react"
import type { DirectoryQuery, PaginatedResponse } from "@iot-os/api-client"
import type { DataFilter, DataTableProps } from "@iot-os/ui/components/data-table"
import { useUrlState } from "@iot-os/ui/hooks/use-url-state"
import { DirectoryError } from "./DirectoryStates"
import { OrganizationSelect, useOrganizationName } from "./OrganizationSelect"
import { useDirectory, useDirectoryParameters } from "../hooks/use-directory"
import { useSearchDraft } from "../hooks/use-search-draft"

/**
 * One admin directory endpoint as DataTable props: search and the
 * organization filter live in the URL, apply once typing pauses, and page on
 * the server. Pages add columns, actions and their CollectionPage.
 */
export function useDirectoryTable<T>(
  load: (query: DirectoryQuery) => Promise<PaginatedResponse<T>>,
  { searchPlaceholder, byOrganization = false }: { searchPlaceholder: string; byOrganization?: boolean },
) {
  const url = useUrlState()
  const query = useDirectoryParameters()
  const { data, error, reload } = useDirectory(load, query)
  const organizationName = useOrganizationName(byOrganization ? query.organization : undefined)
  const [search, setSearch] = useSearchDraft(query.search ?? "", (value) => url.set({ search: value }))
  const organizationFilter = useMemo<DataFilter<T>[]>(
    () =>
      byOrganization
        ? [
            {
              id: "organization",
              label: "Organization",
              // Names the chosen value on its chip; the control does the choosing.
              options: query.organization ? [{ value: query.organization, label: organizationName ?? "Selected organization" }] : [],
              value: query.organization ? [query.organization] : [],
              onChange: (value) => url.set({ organization: value[0] ?? null }),
              control: (
                <OrganizationSelect
                  value={query.organization ?? ""}
                  selectedLabel={organizationName}
                  allLabel="Any organization"
                  onChange={(value) => url.set({ organization: value || null })}
                />
              ),
            },
          ]
        : [],
    [byOrganization, query.organization, organizationName, url],
  )
  const table = {
    rows: data?.data,
    error: error ? <DirectoryError /> : undefined,
    search: {
      label: "Search",
      placeholder: searchPlaceholder,
      value: search,
      onChange: setSearch,
    },
    filters: organizationFilter,
    filtered: Boolean(query.search || query.organization),
    onReset: () => url.clear(["search", "organization"]),
    pagination: {
      page: query.page ?? 1,
      pageSize: query.perPage ?? 25,
      total: data?.meta.total ?? 0,
      pageCount: data?.meta.last_page,
      onPageChange: (page: number) => url.set({ page: page > 1 ? String(page) : null }),
    },
  } satisfies Partial<DataTableProps<T>>
  return { data, reload, query, table }
}
