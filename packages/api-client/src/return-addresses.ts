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
