import { useState } from "react"
import type { Meta, StoryObj } from "@storybook/react-vite"
import { SignOutAddresses } from "@iot-os/ui/components/sign-out-addresses"

const meta: Meta<typeof SignOutAddresses> = { title: "Components/SignOutAddresses", component: SignOutAddresses }
export default meta

function Editable({ returns = "", notice = "", failure, noticeError }: { returns?: string; notice?: string; failure?: string; noticeError?: string }) {
  const [back, setBack] = useState(returns)
  const [told, setTold] = useState(notice)
  return (
    <div className="max-w-md">
      <SignOutAddresses returns={back} onReturnsChange={setBack} notice={told} onNoticeChange={setTold} failure={failure} noticeError={noticeError} />
    </div>
  )
}

/** Folded while neither address is given: most applications need none. */
export const Empty: StoryObj = { render: () => <Editable /> }

/** The last notice did not arrive. */
export const NotDelivered: StoryObj = {
  render: () => (
    <Editable
      returns="https://app.example.com/signed-out"
      notice="https://app.example.com/oauth/backchannel-logout"
      failure="The last sign-out notice was not delivered: the app answered 500. It will be tried again."
    />
  ),
}

/** A problem keeps it open. */
export const Refused: StoryObj = { render: () => <Editable notice="https://elsewhere.example.net/" noticeError="It must be on the same host as a return address." /> }
