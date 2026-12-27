import type { SignInRecord } from "@iot-os/api-client"

/** Why a sign-in ended, for those who manage the app. */
export const endedBecause: Record<NonNullable<SignInRecord["ended_reason"]>, string> = {
  signed_out: "Signed out",
  disconnected: "Disconnected the app",
  member_removed: "Left the organization",
  application_off: "The app was turned off",
}
