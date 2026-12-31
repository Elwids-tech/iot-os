import { useMutation, useQuery } from "@tanstack/react-query"
import { useParams } from "react-router-dom"
import { ApiError } from "@iot-os/api-client"
import { SignInFooter, SignInMark, signInHeader } from "@iot-os/auth/SignInBrand"
import { Button } from "@iot-os/ui/components/button"
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@iot-os/ui/components/card"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { RequestError } from "../components/forms"
import { api } from "../lib/api"

/**
 * Where the link in an email to somebody without an account leads: it stops the emails of one
 * report. Opening it stops nothing, because mail programs open links by themselves.
 */
export default function StopReportEmails() {
  const { token = "" } = useParams()
  const query = useQuery({ queryKey: ["report-email-link", token], queryFn: () => api.reportEmailLink(token), retry: false })
  const stop = useMutation({ mutationFn: () => api.stopReportEmailLink(token) })
  const link = stop.data ?? query.data
  const unknown = query.error instanceof ApiError && query.error.status === 404
  return (
    <main className="flex min-h-svh flex-col items-center justify-center gap-4 bg-muted/30 px-6 py-12 max-md:px-4">
      <Card className="w-full max-w-md">
        <CardHeader className={signInHeader}>
          <SignInMark className="mb-2" />
          <CardTitle>
            <h1>{unknown ? "This link leads nowhere" : link?.stopped ? "You get no more of these emails" : "Stop these emails?"}</h1>
          </CardTitle>
          <CardDescription aria-live="polite">
            {unknown
              ? "Somebody took your address off the report already, or the report is gone. Nothing more is sent."
              : !link
                ? "Reading what this link stops."
                : link.stopped
                  ? `“${link.title}” of ${link.organization} is not sent to you any more.`
                  : `“${link.title}” of ${link.organization} is emailed to you each time it is issued.`}
          </CardDescription>
        </CardHeader>
        {!unknown && (!link || !link.stopped || stop.error) && (
          <>
            <CardContent>
              {query.isPending && <Skeleton className="h-4 w-full" aria-label="Opening" />}
              <RequestError error={query.error ?? stop.error}>
                {query.error && (
                  <Button variant="outline" size="sm" onClick={() => void query.refetch()}>
                    Retry
                  </Button>
                )}
              </RequestError>
            </CardContent>
            {link && (
              <CardFooter className="flex flex-col items-stretch">
                <Button disabled={stop.isPending} onClick={() => stop.mutate()}>
                  {stop.isPending ? "Stopping…" : "Stop these emails"}
                </Button>
              </CardFooter>
            )}
          </>
        )}
      </Card>
      <SignInFooter />
    </main>
  )
}
