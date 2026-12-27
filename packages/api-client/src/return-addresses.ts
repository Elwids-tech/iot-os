// Return addresses of applications people sign in to (spec 052), as someone types them.

/** The addresses in a text of one on each line. */
export function addressesIn(text: string) {
  return text
    .split(/\s+/)
    .map((line) => line.trim())
    .filter(Boolean)
}

const onThisMachine = new Set(["localhost", "127.0.0.1", "[::1]"])

/** Why the API would refuse these return addresses, before asking it; it checks them again. */
export function returnAddressProblem(addresses: string[], { optional = false }: { optional?: boolean } = {}): string | undefined {
  if (addresses.length === 0) return optional ? undefined : "Enter at least one address."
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

/** Why the API would refuse this sign-out notice address: it must be on the host of a return address. */
export function noticeAddressProblem(address: string, returns: string[]): string | undefined {
  if (!address) return undefined
  const problem = returnAddressProblem([address])
  if (problem) return problem
  const url = new URL(address)
  if (url.protocol !== "https:") return `${address} must start with https://.`
  if (url.username || url.password) return "Leave the user name and password out of the address."
  return returns.some((each) => URL.canParse(each) && new URL(each).origin === url.origin) ? undefined : "It must be on the same host as a return address."
}

/** What to say of a sign-out an application was not told of. */
export function noticeFailureText(failure: { http_status: number | null; retrying: boolean }) {
  const answer = failure.http_status === null ? "the app did not answer" : `the app answered ${failure.http_status}`
  return `The last sign-out notice was not delivered: ${answer}.${failure.retrying ? " It will be tried again." : ""}`
}
