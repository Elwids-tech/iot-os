import { FormEvent, useEffect, useRef, useState } from "react"
import type { InvoiceDetail } from "@iot-os/api-client"
import { Alert, AlertDescription } from "@iot-os/ui/components/alert"
import { Button } from "@iot-os/ui/components/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@iot-os/ui/components/dialog"
import { FieldGroup } from "@iot-os/ui/components/field"
import { TextareaField, TextField } from "@iot-os/ui/components/form-fields"
import { formatMoney, moneyInput, parseMoney } from "@iot-os/ui/lib/money"
import { AlertCircleIcon } from "lucide-react"
import { toast } from "sonner"
import { useDiscardGuard } from "../hooks/use-discard-guard"
import { apiClient } from "../lib/api-client"
import { errorMessage, fieldMessages, validationErrors } from "../lib/errors"
import { answerLost, appearedSince, type Entry, type Sent } from "../lib/lost-answer"
import { AppearedSince, SentBefore } from "./AppearedSince"

/**
 * A payment made another way, such as a bank transfer (spec 029 FR-044), up to what is
 * still owed. It settles the invoice once nothing is owed, whether or not cards are on.
 */
export function RecordPaymentDialog({
  invoice,
  open,
  onClose,
  onSaved,
}: {
  invoice: InvoiceDetail
  open: boolean
  onClose: () => void
  onSaved: (invoice: InvoiceDetail) => void
}) {
  const baseline = { amount: moneyInput(invoice.outstanding, invoice.currency), note: "" }
  const [values, setValues] = useState(baseline)
  const [errors, setErrors] = useState<Record<string, string[]> | null>(null)
  const [formError, setFormError] = useState<string | null>(null)
  const [isSubmitting, setIsSubmitting] = useState(false)
  // Set while an answer is lost, with what had appeared on the invoice to show for it.
  const lost = useRef<Sent | null>(null)
  const [appeared, setAppeared] = useState<Entry[]>([])
  // The payment sent before the form changed, once it is known to be on the invoice.
  const [before, setBefore] = useState<Entry | null>(null)
  const dirty = open && (values.amount !== baseline.amount || values.note !== baseline.note)
  const { guard, dialog: discardDialog } = useDiscardGuard(dirty, {
    title: "Discard this payment?",
    description: lost.current || before ? "Nothing more is sent." : "Nothing is recorded.",
  })
  const money = (amount: number) => formatMoney(amount, invoice.currency)

  /**
   * Reads the invoice again after a lost answer. Closes when the payment sent is clearly
   * there; otherwise shows what has appeared, for the person to decide on. False when
   * nothing has.
   */
  async function readAgain(sent: Sent, form: { amount: number; text: string }): Promise<boolean> {
    const fresh = await apiClient.adminInvoice(invoice.uuid)
    onSaved(fresh)
    const { found, mine } = appearedSince(
      fresh.payments
        .filter((payment) => payment.method === "outside")
        .map((payment) => ({ uuid: payment.uuid, amount: payment.amount, text: payment.note ?? "", at: payment.at })),
      sent,
    )
    if (mine) {
      lost.current = null
      // A form changed since is another payment: whether to send it too is their decision.
      if (form.amount !== sent.amount || form.text !== sent.text) {
        setBefore(mine)
        return true
      }
      toast.success(`A payment of ${money(mine.amount)} is on the invoice. Nothing more was sent.`)
      onClose()
      return true
    }
    // Shown now, so sending again is their decision, unless something newer turns up.
    for (const entry of found) sent.known.add(entry.uuid)
    setAppeared(found)
    return found.length > 0
  }

  useEffect(() => {
    setValues(baseline)
    setErrors(null)
    setFormError(null)
    setAppeared([])
    setBefore(null)
  }, [open])

  function cancel() {
    if (!isSubmitting) guard(onClose)
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const amount = parseMoney(values.amount, invoice.currency)
    if (!amount || amount > invoice.outstanding) {
      setErrors({ amount: [`Enter an amount above 0 and up to ${money(invoice.outstanding)}, what is still owed.`] })
      return
    }
    if (!values.note.trim()) {
      setErrors({ note: ["Say how it was paid, such as the transfer's reference."] })
      return
    }
    setErrors(null)
    setFormError(null)
    setAppeared([])
    setBefore(null)
    setIsSubmitting(true)
    const form = { amount, text: values.note.trim() }
    let sent = lost.current
    try {
      if (sent && (await readAgain(sent, form))) return
      sent = { ...form, at: Date.now(), known: sent?.known ?? new Set(invoice.payments.map((payment) => payment.uuid)) }
      const saved = await apiClient.recordInvoicePayment(invoice.uuid, { amount, note: form.text })
      lost.current = null
      toast.success(`Payment of ${money(amount)} recorded`)
      onSaved(saved)
      onClose()
    } catch (error) {
      const fields = validationErrors(error)
      setErrors(fields)
      if (fields) return
      if (!sent || !answerLost(error)) {
        setFormError(errorMessage(error))
        return
      }
      lost.current = sent
      if (!(await readAgain(sent, form).catch(() => false)))
        setFormError("The answer was lost, so the payment may or may not have been recorded. Check the invoice's payments before you try again.")
    } finally {
      setIsSubmitting(false)
    }
  }

  const field = (key: string) => fieldMessages(errors, key)?.join(" ")
  // Read again after a lost answer, the invoice may be paid by now: then there is nothing to invite.
  const settled = invoice.outstanding <= 0
  const nothingOwed = "Nothing is owed any more, so there is no other payment to record."

  return (
    <>
      <Dialog open={open} onOpenChange={(next) => !next && cancel()}>
        <DialogContent showCloseButton={!isSubmitting}>
          <DialogHeader>
            <DialogTitle>Record a payment on {invoice.number}</DialogTitle>
            <DialogDescription>
              For a payment made another way, such as a bank transfer. {money(invoice.outstanding)} is still owed; the invoice
              reads paid once nothing is.
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={submit}>
            <FieldGroup>
              <TextField
                label={`Amount (${invoice.currency})`}
                value={values.amount}
                inputMode="decimal"
                className="max-w-40 tabular-nums"
                required
                error={field("amount")}
                onChange={(event) => setValues((current) => ({ ...current, amount: event.target.value }))}
              />
              <TextareaField
                label="Note"
                value={values.note}
                maxLength={1000}
                rows={2}
                required
                help="How it was paid, such as the transfer's reference. Owners never see it."
                error={field("note")}
                onChange={(event) => setValues((current) => ({ ...current, note: event.target.value }))}
              />
              {appeared.length ? (
                <AppearedSince entries={appeared} currency={invoice.currency}>
                  {settled ? nothingOwed : "If yours is not there, record it again. If it is, cancel."}
                </AppearedSince>
              ) : null}
              {before ? (
                <SentBefore entry={before} currency={invoice.currency}>
                  {settled ? nothingOwed : "If this is another payment, record it too. If it is the same one, cancel."}
                </SentBefore>
              ) : null}
              {formError ? (
                <Alert variant="destructive">
                  <AlertCircleIcon />
                  <AlertDescription>{formError}</AlertDescription>
                </Alert>
              ) : null}
            </FieldGroup>
            <DialogFooter className="mt-4">
              <Button type="button" variant="outline" onClick={cancel} disabled={isSubmitting}>
                Cancel
              </Button>
              <Button type="submit" disabled={isSubmitting || settled}>
                {isSubmitting ? "Recording…" : "Record payment"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
      {discardDialog}
    </>
  )
}
