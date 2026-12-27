import type { SignInRecord } from "@iot-os/api-client"

/** The addresses in a text of one on each line. */
export function addressesIn(text: string) {
  return text
    .split(/\s+/)
    .map((line) => line.trim())
    .filter(Boolean)
}

const onThisMachine = new Set(["localhost", "127.0.0.1", "[::1]"])

/** Why the API would refuse these return addresses, before asking it; it checks them again. */
export function returnAddressProblem(addresses: string[]): string | undefined {
  if (addresses.length === 0) return "Enter at least one address."
  if (addresses.length > 5) return "Enter at most 5 addresses."
  if (new Set(addresses).size !== addresses.length) return "Enter each address once."
  for (const address of addresses) {
    let url: URL
    try {
      url = new URL(address)
    } catch {
      return `${address} is not a full address. It starts with https://.`
    }
    if (url.protocol !== "https:" && !(url.protocol === "http:" && onThisMachine.has(url.hostname))) return `${address} must start with https://.`
    if (address.includes("#")) return `${address} must not have a # part.`
  }
  return undefined
}

/** Why a sign-in ended, for those who manage the app. */
export const endedBecause: Record<NonNullable<SignInRecord["ended_reason"]>, string> = {
  signed_out: "Signed out",
  disconnected: "Disconnected the app",
  member_removed: "Left the organization",
  application_off: "The app was turned off",
}
