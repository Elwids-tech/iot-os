import { ShieldAlertIcon } from "lucide-react"

import { Alert, AlertDescription, AlertTitle } from "@iot-os/ui/components/alert"
import { Button } from "@iot-os/ui/components/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { FieldGroup } from "@iot-os/ui/components/field"
import { ValueField } from "@iot-os/ui/components/form-fields"

/** An application people sign in to with their account here, as it was just registered. */
export type SignInCredentialsApp = { name: string; issuer: string; client_id: string; client_secret?: string }

/** What to paste into the application. The secret is only ever here, so nothing but Done closes it. */
export function SignInCredentials({
  shown,
  onClose,
}: {
  shown: { app: SignInCredentialsApp; replaced: boolean } | null
  onClose: () => void
}) {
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
