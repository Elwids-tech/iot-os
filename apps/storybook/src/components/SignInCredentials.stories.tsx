import { useState } from "react"
import type { Meta, StoryObj } from "@storybook/react-vite"
import { Button } from "@iot-os/ui/components/button"
import { SignInCredentials } from "@iot-os/ui/components/sign-in-credentials"

const meta: Meta<typeof SignInCredentials> = { title: "Components/SignInCredentials", component: SignInCredentials }
export default meta

const app = {
  name: "Shift log",
  issuer: "https://api.example.com",
  client_id: "0f8e7d6c-5b4a-4c3d-9e2f-1a0b9c8d7e6f",
  client_secret: "example-secret-shown-once",
}

/**
 * What to paste into an application that signs people in with their account here. The secret is
 * shown this once, so only Done closes it. Replacing a secret shows no issuer: it did not change.
 */
export const States: StoryObj = {
  render: function Shown() {
    const [shown, setShown] = useState<{ app: typeof app | Omit<typeof app, "client_secret">; replaced: boolean } | null>(null)
    const { client_secret: _, ...public_ } = app
    return (
      <div className="flex flex-wrap gap-2">
        <Button onClick={() => setShown({ app, replaced: false })}>Added</Button>
        <Button variant="outline" onClick={() => setShown({ app: public_, replaced: false })}>Without a secret</Button>
        <Button variant="outline" onClick={() => setShown({ app, replaced: true })}>Secret replaced</Button>
        <SignInCredentials shown={shown} onClose={() => setShown(null)} />
      </div>
    )
  },
}
