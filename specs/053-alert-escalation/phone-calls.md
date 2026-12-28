# Phone calls, for when a customer asks

Set aside on 2026-12-26 by the owner. Nothing here is part of this spec's delivery. A call would
be one more column in a policy's grid, on the same Twilio account as SMS, and would start with a
spec of its own. Calls have no allowance in the plans yet; they would need one.

A call is the only channel of our own that is meant to wake somebody. It rings the same
verified number SMS uses, from the same account, and speaks with a synthesized voice:

> "This is Elwids with a critical alert for Harbour Foods. Walk-in cooler 3: too warm. Nobody
> has answered for 25 minutes. Press 1 to take it. Press 2 to pass it to the next person.
> Press 9 to hear this again."

A white-labelled organization's calls use its own brand's name.

- **Why a key press.** A phone answered by voicemail looks answered. Only a key proves that a
  person heard the alert.
- **Why it rings twice.** Phones on Do Not Disturb can let through a second call from the same
  number within minutes, if the person's settings allow it. It helps and is not certain, so
  people are also asked to save the number as a contact that may always ring.
- **Why people must opt in.** In the United States, an artificial voice calling a mobile needs
  the person's consent
  ([FCC, February 2024](https://www.mayerbrown.com/en/insights/publications/2024/02/fcc-declares-authority-and-intent-to-regulate-ai-generated-calls-under-the-tcpa)).
  Canada is [reviewing its rules](https://crtc.gc.ca/eng/archive/2026/2026-132.htm) for
  synthesized voices. Both need a legal check before calls are released.

What a call must do:

- Calls MUST go only to a number its owner has verified, and only after that person
  turned calls on for themselves and agreed to automated calls. The agreement and its time
  MUST be kept. Calls are for critical alerts unless the person chooses warnings as well.
- A call MUST say who is calling, the organization, what raised the alert, for which
  device and how long it has gone without an answer, then offer: 1 to acknowledge, 2 to pass
  it to the next step now, 9 to hear it again. It MUST hold no readings.
- Only a key press MUST count as being reached. Voicemail, no answer, a busy line
  and a call that ends without a key press count as not reached, and no voicemail is left.
- An unanswered call MUST be tried once more within 3 minutes, then given up.
- Pressing 1 MUST acknowledge the alert in the name of the number's owner and record
  that it was done by phone. Calls to others about that alert that are still ringing MUST end.
