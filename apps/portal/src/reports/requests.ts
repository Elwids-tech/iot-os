import { useQuery } from "@tanstack/react-query"
import type { ReportOpenEdition } from "@iot-os/api-client"
import { api } from "../lib/api"

export const reportKey = (org: string, report: string) => ["report", org, report]
export const editionKey = (org: string, report: string, edition: string) => ["report", org, report, "edition", edition]

export const recipientsKey = (org: string, report: string) => ["report-recipients", org, report]

/** Whether figures of the draft are still being read. */
export const isCalculating = (edition: Pick<ReportOpenEdition, "calculation"> | undefined | null) => edition?.calculation?.status === "queued" || edition?.calculation?.status === "running"

export const useReport = (org: string, report: string) => useQuery({ queryKey: reportKey(org, report), queryFn: () => api.report(org, report), enabled: Boolean(report) })

/** An edition. A draft is asked for again every second while its figures are being read, then no more. */
export const useEdition = (org: string, report: string, edition: string | undefined) =>
  useQuery({
    queryKey: editionKey(org, report, edition ?? ""),
    queryFn: () => api.reportEdition(org, report, edition!),
    enabled: Boolean(edition),
    refetchInterval: (query) => (isCalculating(query.state.data) ? 1000 : false),
    // An issued edition does not change, and a draft is this page's own.
    refetchOnWindowFocus: false,
  })

/** The logo as data, so that it stays while presenting without a connection. */
export const useEditionLogo = (org: string, report: string, edition: string | undefined, has: boolean | undefined) =>
  useQuery({
    queryKey: ["report-logo", org, report, edition],
    queryFn: async () => {
      const file = await api.reportEditionLogo(org, report, edition!)
      return new Promise<string>((resolve, reject) => {
        const reader = new FileReader()
        reader.onload = () => resolve(String(reader.result))
        reader.onerror = () => reject(reader.error ?? new Error("The logo could not be read."))
        reader.readAsDataURL(file)
      })
    },
    enabled: Boolean(edition && has),
    staleTime: Infinity,
    retry: false,
  }).data
