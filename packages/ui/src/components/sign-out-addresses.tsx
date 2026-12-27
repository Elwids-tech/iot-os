import { ChevronDownIcon } from "lucide-react"

import { Button } from "@iot-os/ui/components/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@iot-os/ui/components/collapsible"
import { FieldGroup } from "@iot-os/ui/components/field"
import { TextField, TextareaField } from "@iot-os/ui/components/form-fields"

/**
 * What an application people sign in to may say about signing out: where people go back to,
 * and where it is told. Few applications need either, so they stay folded until opened, or
 * until one of them has a value or a problem.
 */
export function SignOutAddresses({
  returns,
  onReturnsChange,
  returnsError,
  notice,
  onNoticeChange,
  noticeError,
  failure,
}: {
  returns: string
  onReturnsChange: (returns: string) => void
  returnsError?: string
  notice: string
  onNoticeChange: (notice: string) => void
  noticeError?: string
  /** Why the last notice did not arrive. */
  failure?: string
}) {
  const needed = Boolean(returnsError || noticeError)
  return (
    <Collapsible defaultOpen={Boolean(returns || notice)} {...(needed ? { open: true } : {})}>
      <CollapsibleTrigger asChild>
        <Button type="button" variant="link" className="link-target group/sign-out h-auto gap-1 p-0">
          Signing out (optional)
          <ChevronDownIcon aria-hidden="true" className="transition-transform group-data-[state=open]/sign-out:rotate-180" />
        </Button>
      </CollapsibleTrigger>
      <CollapsibleContent>
        <FieldGroup className="pt-4">
          <TextareaField
            label="Sign-out return addresses"
            rows={2}
            value={returns}
            placeholder="https://app.example.com/signed-out"
            help="Where the app may send people after they sign out here. One on each line, up to 5."
            error={returnsError}
            onChange={(event) => onReturnsChange(event.target.value)}
          />
          <TextField
            label="Sign-out notice address"
            type="url"
            maxLength={2000}
            value={notice}
            placeholder="https://app.example.com/oauth/backchannel-logout"
            help="Told when someone's sign-in ends, so the app can end its own session. It may call this back-channel logout."
            error={noticeError}
            onChange={(event) => onNoticeChange(event.target.value)}
          />
          {failure && (
            <p role="status" className="text-body text-destructive">
              {failure}
            </p>
          )}
        </FieldGroup>
      </CollapsibleContent>
    </Collapsible>
  )
}
