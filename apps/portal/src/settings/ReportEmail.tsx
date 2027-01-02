import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import { SwitchField } from "@iot-os/ui/components/form-fields"
import { Panel, PanelContent, PanelDescription, PanelHeader, PanelTitle } from "@iot-os/ui/components/panel"
import { RequestError } from "../components/forms"
import { api } from "../lib/api"
import { useAdministration } from "../members/shared"

/** Whether reports may leave the organization by email (spec 046, FR-041). */
export function ReportEmailPanel() {
  const { org, organization } = useAdministration()
  const cache = useQueryClient()
  const key = ["report-email", org]
  const offered = Boolean(organization?.capabilities?.reports)
  const editable = Boolean(organization?.capabilities?.manage_administration)
  const query = useQuery({ queryKey: key, queryFn: () => api.reportEmailSetting(org), enabled: offered })
  const save = useMutation({
    mutationFn: (outside: boolean) => api.saveReportEmailSetting(org, outside),
    onSuccess: (now) => {
      cache.setQueryData(key, now)
      toast.success(now.outside ? "Reports can be emailed to people without an account" : "Reports are emailed to members only")
    },
  })
  if (!offered) return null
  return (
    <Panel aria-labelledby="report-email">
      <PanelHeader>
        <PanelTitle id="report-email">Reports by email</PanelTitle>
        <PanelDescription>Members get a link and sign in to read a report.</PanelDescription>
      </PanelHeader>
      <PanelContent className="flex flex-col gap-3">
        <SwitchField
          label="Also send reports to people without an account"
          description={`They get the PDF, with every figure in it, and it cannot be taken back.${editable ? "" : " Only people who may manage the organization can change this."}`}
          checked={save.isPending ? save.variables : (query.data?.outside ?? false)}
          disabled={!editable || query.isPending || save.isPending}
          onCheckedChange={(outside) => save.mutate(outside)}
        />
        <RequestError error={query.error ?? save.error} />
      </PanelContent>
    </Panel>
  )
}
