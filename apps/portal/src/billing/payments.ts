import { ApiError, type InvoiceSummary, type OwnedBillingAccount } from "@iot-os/api-client"
import { toast } from "sonner"
import { api } from "../lib/api"

/**
 * What can still be paid online: an issued invoice awaiting payment, or whose charge
 * failed, with no payment Stripe has yet to answer.
 */
export const payable = (invoice: InvoiceSummary) =>
  ["pending", "failed"].includes(invoice.payment_status) && invoice.outstanding > 0 && !invoice.payment_processing

/** Opens Stripe's page to pay what is still owed on an invoice. */
export async function payOnline(accountUuid: string, invoice: Pick<InvoiceSummary, "uuid" | "number">) {
  try {
    const { url } = await api.invoiceCheckout(accountUuid, invoice.uuid)
    window.location.assign(url)
  } catch (error) {
    // A 409 says why it cannot be paid online: nothing owed, a payment processing, or too little for a card.
    const reason = error instanceof ApiError && error.status === 409 ? (error.payload as { message?: string } | null)?.message : undefined
    toast.error(reason ?? `Could not open Stripe's page for ${invoice.number}. Try again.`)
  }
}

/**
 * Back from Stripe's page: the API asks Stripe how the payment stands, so the invoice reads
 * processing or paid before Stripe's event arrives. Failing that, the event still settles it.
 */
export async function checkoutReturned(accountUuid: string, invoiceUuid: string, session: string): Promise<void> {
  await api.invoiceCheckoutReturned(accountUuid, invoiceUuid, session).catch(() => undefined)
}

const leftWith = (accountUuid: string) => `card-left-with:${accountUuid}`
const told = (card: OwnedBillingAccount["payment_method"]) => JSON.stringify(card && [card.brand, card.last_four, card.expires])

/**
 * Whether the account's card is the one just saved on Stripe's page, and not the one it is
 * replacing: Stripe's event can arrive after the owner. Any card counts when this tab does
 * not know what card was there.
 */
export function cardArrived(account: OwnedBillingAccount): boolean {
  if (!account.payment_method) return false
  try {
    return sessionStorage.getItem(leftWith(account.uuid)) !== told(account.payment_method)
  } catch {
    return true // Blocked storage.
  }
}

/** Opens Stripe's page to save a card; it comes back to Billing accounts. False when it could not open. */
export async function addCard(account: OwnedBillingAccount): Promise<boolean> {
  try {
    const { url } = await api.paymentMethodCheckout(account.uuid)
    try {
      sessionStorage.setItem(leftWith(account.uuid), told(account.payment_method))
    } catch {
      // Blocked storage: back from Stripe, any card counts as the new one.
    }
    window.location.assign(url)
    return true
  } catch {
    toast.error("Could not open Stripe's page. Try again.")
    return false
  }
}
