import { useSearchParams } from "react-router-dom"
import { useMutation } from "@tanstack/react-query"
import { Button } from "@iot-os/ui/components/button"
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@iot-os/ui/components/card"
import { isSignOutUrl } from "../agents/model"
import { RequestError } from "../components/forms"
import { apiBaseUrl } from "../lib/api"

/**
 * /sign-out: an application sent the person here to sign out, without showing that it is
 * their sign-in that ends (spec 052 US4). Anybody can make such a link, so the person is
 * asked. The API then says where they go: back to the application, or to the sign-in page.
 */
export default function SignOutPage({ email, onSignOut }: { email: string; onSignOut: () => Promise<void> }) {
  const [params] = useSearchParams()
  const address = params.get("return") ?? ""
  const allowed = isSignOutUrl(address, apiBaseUrl)
  const leave = useMutation({
    mutationFn: async () => {
      await onSignOut()
      window.location.assign(allowed ? address : "/")
    },
  })
  return (
    <main className="flex min-h-svh items-center justify-center p-5">
      <Card className="w-full max-w-md">
        <CardHeader>
          <CardTitle>
            <h1>Sign out here too?</h1>
          </CardTitle>
          <CardDescription>
            An app asks to sign you out of your account here, <span className="font-medium wrap-anywhere text-foreground">{email}</span>. Unsaved changes in your other tabs are lost.
          </CardDescription>
        </CardHeader>
        {leave.error && (
          <CardContent>
            <RequestError error={leave.error} />
          </CardContent>
        )}
        <CardFooter className="flex justify-end gap-2">
          <Button variant="outline" disabled={leave.isPending} onClick={() => window.location.assign("/")}>
            Stay signed in
          </Button>
          <Button disabled={leave.isPending || leave.isSuccess} onClick={() => leave.mutate()}>
            {leave.isPending || leave.isSuccess ? "Signing out…" : "Sign out"}
          </Button>
        </CardFooter>
      </Card>
    </main>
  )
}
