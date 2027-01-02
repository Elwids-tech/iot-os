import { test, expect, type Page } from "@playwright/test"
import { expectPhoneFit } from "./support/phone-fit"
import { accessible, ago, base, device, id, plant, setup, warm } from "./support/alerts-mock"

/*
 * Alerts on a phone (spec 056, US2 and US3): the list, one alert, what I was told, the event
 * log, and pulling a page down. Nothing may look acknowledged before the API said so (SC-007).
 */

const view = (page: Page, name: string) => page.getByRole("radiogroup", { name: "Alerts to show" }).getByRole("radio", { name: new RegExp(`^${name}`) })
const open = (page: Page) => page.getByRole("list", { name: /^Alerts, \d+ not acknowledged$/ })
const done = (page: Page) => page.getByRole("list", { name: /^Alerts, \d+ acknowledged, still active$/ })
const more = (page: Page) => page.getByRole("button", { name: "More actions" })

test.use({ viewport: { width: 390, height: 844 }, hasTouch: true })

test("opens on what waits for me, saying why, with the first alert in the top quarter", async ({ page }) => {
  const state = await setup(page)
  await page.goto(base)
  const first = open(page).getByRole("listitem").first()
  await expect(first).toContainText("Too warm — Cold room 2")
  await expect(first).toContainText("8.4 °C, limit 5.0 °C")
  await expect(first).toContainText(/Critical · Cold store · 11 min/)
  await expect(open(page).getByRole("listitem")).toHaveCount(2)
  await expect(open(page).getByRole("listitem").nth(1)).toContainText(/Last heard /)
  await expect(page.getByRole("heading", { name: "2 not acknowledged" })).toBeVisible()
  await expect(done(page).getByRole("listitem")).toContainText("with Maya")
  // The view counts rows, as the headings do: a source that repeated counts once.
  await expect(view(page, "For you")).toHaveAccessibleName(/\b3$/)
  // SC-002: within the top quarter of 844 px, and no bell (FR-018).
  expect((await first.boundingBox())!.y).toBeLessThan(844 / 4)
  await expect(page.getByRole("button", { name: /^Notifications/ })).toHaveCount(0)
  await expect(page).toHaveURL(new RegExp(`${base}$`))
  await expectPhoneFit(page)
  await accessible(page)
  await view(page, "All active").click()
  await expect(open(page).getByRole("listitem")).toHaveCount(3)
  await expect(open(page)).toContainText("14 devices behind it, last heard")
  await view(page, "Cleared").click()
  await expect(page.getByRole("list", { name: "Alerts, 1 cleared" })).toContainText("Cleared after 11 min")
  expect(state.errors).toEqual([])
})

test("opens on all active when nothing waits for me, and an address wins", async ({ page }) => {
  await setup(page, { alerts: plant().map((alert) => ({ ...alert, mine: false })) })
  await page.goto(base)
  await expect(open(page).getByRole("listitem")).toHaveCount(3)
  await expect(view(page, "All active")).toBeChecked()
  await page.goto(`${base}?for=me`)
  await expect(page.getByText("Nothing waits for you")).toBeVisible()
  await expectPhoneFit(page)
  await page.getByRole("button", { name: "See all active" }).click()
  await expect(open(page).getByRole("listitem")).toHaveCount(3)
  await page.goto(`${base}?search=dock`)
  await expect(view(page, "All active")).toBeChecked()
  await expect(open(page).getByRole("listitem")).toHaveCount(1)
})

test("a row shows an alert as acknowledged only once the platform said so", async ({ page }) => {
  const state = await setup(page)
  let answer = () => {}
  state.hold = new Promise((resolve) => (answer = resolve))
  await page.goto(base)
  await expect(page.getByRole("link", { name: /^Alerts.*2/ })).toBeVisible()
  await open(page).getByRole("button", { name: "Acknowledge Too warm — Cold room 2" }).click()
  await expect(page.getByRole("button", { name: "Acknowledging Too warm — Cold room 2" })).toBeVisible()
  await page.waitForTimeout(300)
  await expect(open(page).getByRole("listitem")).toHaveCount(2)
  await expect(done(page).getByRole("listitem")).toHaveCount(1)
  answer()
  await expect(done(page).getByRole("listitem")).toHaveCount(2)
  await expect(open(page).getByRole("listitem")).toHaveCount(1)
  await expect(page.getByText("Acknowledged Too warm — Cold room 2.")).toBeVisible()
  await expect(page.getByRole("link", { name: /^Alerts.*1/ })).toBeVisible()
  expect(state.acknowledgements).toEqual([{ alert_uuids: [id(1)] }])
  expect(state.errors).toEqual([])
})

test("a refusal stays on its row, which does not move", async ({ page }) => {
  const state = await setup(page)
  state.refuse = 403
  await page.goto(base)
  await open(page).getByRole("button", { name: "Acknowledge Too warm — Cold room 2" }).click()
  const row = open(page).getByRole("listitem").first()
  await expect(row.getByRole("alert")).toContainText("Not acknowledged. You do not have permission")
  await expect(row.getByRole("button", { name: "Acknowledge Too warm — Cold room 2" })).toBeVisible()
  await expect(open(page).getByRole("listitem")).toHaveCount(2)
  await expectPhoneFit(page)
  // Trying again takes the old reason away.
  state.refuse = 0
  await row.getByRole("button", { name: /^Acknowledge/ }).click()
  await expect(done(page).getByRole("listitem")).toHaveCount(2)
  await expect(page.getByRole("alert")).toHaveCount(0)
})

test("repeats share a row and are acknowledged together, only those the list shows", async ({ page }) => {
  const again = (number: number, mine: boolean) => warm(number, "Cold room 2", { device_uuid: device(1), mine, activated_at: ago(number) })
  const state = await setup(page, { alerts: [again(11, true), again(12, true), again(13, false)] })
  await page.goto(base)
  await expect(open(page).getByRole("listitem")).toContainText("2 times")
  await open(page).getByRole("button", { name: "Acknowledge 2 alerts of Too warm — Cold room 2" }).click()
  await expect(page.getByText("Acknowledged 2 alerts.")).toBeVisible()
  expect(state.acknowledgements).toEqual([{ alert_uuids: [id(11), id(12)] }])
  expect(state.alerts.find((alert) => alert.uuid === id(13))!.acknowledged_at).toBeNull()
})

test("selecting acknowledges several, after asking", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${base}?condition=active`)
  await expect(open(page)).toBeVisible()
  await expect(page.getByRole("checkbox")).toHaveCount(0)
  await more(page).click()
  await page.getByRole("button", { name: "Select", exact: true }).click()
  await expect(page.getByRole("heading", { level: 1, name: "Select" })).toBeVisible()
  await page.getByRole("checkbox", { name: "Select Too warm — Cold room 2" }).click()
  // The whole row ticks, and does not open.
  await page.getByText("Device offline — Loading dock sensor").click()
  await expect(page.getByRole("heading", { level: 1, name: "2 selected" })).toBeVisible()
  await expect(page.getByRole("checkbox", { name: "Select Too warm — Cold room 4" })).toBeDisabled()
  await expectPhoneFit(page)
  await accessible(page)
  await page.getByRole("button", { name: "Acknowledge 2 alerts" }).click()
  await page.getByRole("alertdialog").getByRole("button", { name: "Acknowledge" }).click()
  await expect(page.getByText("Acknowledged 2 alerts.")).toBeVisible()
  await expect(page.getByRole("heading", { level: 1, name: "Alerts" })).toBeVisible()
  expect(state.acknowledgements).toEqual([{ alert_uuids: [id(1), id(2)] }])
  // Selecting stops without doing anything.
  await more(page).click()
  await page.getByRole("button", { name: "Select", exact: true }).click()
  await page.getByRole("button", { name: "Stop selecting" }).click()
  await expect(page.getByRole("checkbox")).toHaveCount(0)
})

test("search, filters, sorting and what else Alerts had are in the header", async ({ page }) => {
  await setup(page)
  await page.goto(base)
  await expect(open(page)).toBeVisible()
  await page.getByRole("button", { name: "Search alerts" }).click()
  await page.getByRole("searchbox", { name: "Search alerts" }).fill("dock")
  await expect(open(page).getByRole("listitem")).toHaveCount(1)
  // It narrowed the view that showed, not all active ones.
  await expect(page).toHaveURL(/for=me/)
  await expectPhoneFit(page)
  await page.getByRole("button", { name: "Cancel" }).click()
  await expect(open(page).getByRole("listitem")).toHaveCount(2)
  await page.getByRole("button", { name: "Filters", exact: true }).click()
  const sheet = page.getByRole("dialog", { name: "Filter alerts" })
  for (const name of ["Show", "Acknowledgement", "Kind", "Device", "Place, and below", "Workflow", "Repeats"]) await expect(sheet.getByText(name, { exact: true }).first()).toBeVisible()
  await expect(sheet.getByRole("checkbox", { name: "Opened while muted" })).toBeVisible()
  await expectPhoneFit(page)
  await sheet.getByRole("radio", { name: "Both" }).click()
  await page.keyboard.press("Escape")
  await expect(page.getByRole("list", { name: "Alerts, 4 alerts" })).toBeVisible()
  await expect(page.getByRole("group", { name: "Active filters" })).toContainText("Active and cleared")
  await more(page).click()
  const list = page.getByRole("dialog", { name: "More actions" })
  for (const name of ["What I was told", "Event log", "Notification settings"]) await expect(list.getByRole("link", { name })).toBeVisible()
  await expectPhoneFit(page)
  await list.getByRole("button", { name: "Show oldest first" }).click()
  await expect(page).toHaveURL(/sort=activated/)
})

test("someone who may not acknowledge gets no checks, no selecting and no button", async ({ page }) => {
  await setup(page, { manage: false })
  await page.goto(base)
  await expect(open(page).getByRole("listitem")).toHaveCount(2)
  await expect(page.getByRole("button", { name: /^Acknowledge/ })).toHaveCount(0)
  await more(page).click()
  await expect(page.getByRole("link", { name: "Event log" })).toBeVisible()
  await expect(page.getByRole("button", { name: "Select", exact: true })).toHaveCount(0)
  await page.goto(`${base}/${id(1)}`)
  await expect(page.getByRole("heading", { level: 1, name: "Too warm — Cold room 2" })).toBeVisible()
  await expect(page.getByRole("button", { name: "Acknowledge alert" })).toHaveCount(0)
  await expect(page.getByRole("button", { name: "Ask why" })).toBeVisible()
})

test("when readings cannot be read the list still says what it knows", async ({ page }) => {
  await setup(page, { readings: false })
  await page.goto(base)
  await expect(page.getByText("Readings cannot be read right now.")).toBeVisible()
  await expect(open(page).getByRole("listitem").first()).toContainText("Limit 5.0 °C")
  await expectPhoneFit(page)
})

test("a viewer acknowledges what told them, a repeat among their own too", async ({ page }) => {
  const told = { mine: true, may_acknowledge: true }
  const state = await setup(page, {
    manage: false,
    alerts: [
      warm(11, "Cold room 2", { ...told, device_uuid: device(1) }),
      warm(12, "Cold room 2", { ...told, device_uuid: device(1), activated_at: ago(30) }),
      // Assigned to them, which tells nobody: it is theirs, but not theirs to acknowledge.
      warm(13, "Cold room 2", { mine: true, device_uuid: device(1), activated_at: ago(50) }),
      warm(14, "Cold room 4"),
    ],
  })
  await page.goto(`${base}?for=me`)
  await open(page).getByRole("button", { name: /^Acknowledge .*Cold room 2$/ }).click()
  await expect(page.getByText("Acknowledged 2 alerts.")).toBeVisible()
  expect(state.acknowledgements).toEqual([{ alert_uuids: [id(11), id(12)] }])

  // Among everybody's, a source of several can hold some that did not tell them.
  for (const alert of state.alerts) alert.acknowledged_at = null
  await page.goto(`${base}?condition=active`)
  await expect(page.getByRole("link", { name: /Cold room 4/ })).toBeVisible()
  await expect(page.getByRole("button", { name: /^Acknowledge/ })).toHaveCount(0)

  await page.goto(`${base}/${id(11)}`)
  await page.getByRole("button", { name: "Acknowledge alert" }).click()
  await expect(page.getByRole("status").filter({ hasText: /Acknowledged by Sam, / })).toBeVisible()
  await expect(page.getByRole("combobox", { name: "Assignee" })).toHaveCount(0)
  expect(state.errors).toEqual([])
})

test("one alert says what happened first, and is acknowledged under the thumb", async ({ page }) => {
  const state = await setup(page)
  let answer = () => {}
  state.hold = new Promise((resolve) => (answer = resolve))
  await page.goto(`${base}/${id(1)}`)
  const detail = page.getByRole("region", { name: "Alert detail" })
  await expect(page.getByRole("heading", { level: 1, name: "Too warm — Cold room 2" })).toBeVisible()
  await expect(detail.getByText(/^Active for 11 min/)).toBeVisible()
  const happened = detail.getByRole("region", { name: "What happened" })
  await expect(happened).toContainText("8.4 °C")
  await expect(happened).toContainText(/Latest Temperature, /)
  await expect(happened).toContainText("Temperature went above 5 °C.")
  await expect(happened.getByRole("img", { name: /around this alert/ })).toBeInViewport({ ratio: 1 })
  // Everything the page had is still here (US3, scenario 2).
  for (const label of ["Device", "Place", "Assigned to", "Automation", "Dashboards", "Activated", "Acknowledgement"]) await expect(detail.getByText(label, { exact: true }).first()).toBeVisible()
  await expect(detail.getByRole("link", { name: "Cold room 2", exact: true })).toBeVisible()
  await expect(detail.getByRole("link", { name: "Cold chain" })).toBeVisible()
  await expect(detail.getByRole("combobox", { name: "Assignee" })).toBeVisible()
  await expect(detail.getByText("Door was left open")).toBeVisible()
  await expect(detail.getByLabel("Add a comment")).toBeVisible()
  await expect(detail.getByRole("button", { name: "Retry push" })).toBeVisible()
  await expect(detail.getByRole("button", { name: /^Raised 2 times/ })).toBeVisible()
  await expectPhoneFit(page)
  await accessible(page)
  await expect.poll(() => state.read).toEqual([{ alert_uuid: id(1) }])
  const button = page.getByRole("button", { name: "Acknowledge alert" })
  await expect(button).toBeInViewport({ ratio: 1 })
  // The page's own bar takes the tab bar's place.
  await expect(page.getByRole("navigation", { name: "Main", exact: true })).toBeHidden()
  await button.click()
  await expect(page.getByRole("button", { name: "Acknowledging…" })).toBeDisabled()
  await expect(page.getByText(/Acknowledged by/)).toHaveCount(0)
  answer()
  await expect(page.getByRole("status").filter({ hasText: /Acknowledged by Sam, / })).toBeInViewport({ ratio: 1 })
  await expect(page.getByRole("button", { name: "Ask why" })).toBeInViewport({ ratio: 1 })
  await expectPhoneFit(page)
  expect(state.errors).toEqual([])
})

test("a refused acknowledgement is said over the button", async ({ page }) => {
  const state = await setup(page)
  state.refuse = 403
  await page.goto(`${base}/${id(1)}`)
  await page.getByRole("button", { name: "Acknowledge alert" }).click()
  await expect(page.getByRole("alert").filter({ hasText: "You do not have permission" })).toBeInViewport({ ratio: 1 })
  await expect(page.getByRole("button", { name: "Acknowledge alert" })).toBeEnabled()
  await expect(page.getByText(/Acknowledged by/)).toHaveCount(0)
})

test("an offline alert, a gateway's and a cleared one each say their own", async ({ page }) => {
  await setup(page)
  await page.goto(`${base}/${id(2)}`)
  const detail = page.getByRole("region", { name: "Alert detail" })
  await expect(detail.getByText(/^Loading dock sensor has been offline since /)).toBeVisible()
  await expect(detail.getByText("Missed check-in")).toBeVisible()
  await detail.getByRole("button", { name: "Offline details" }).click()
  await expect(detail.getByText("Reporting interval", { exact: true })).toBeVisible()
  await expectPhoneFit(page)
  await page.goto(`${base}/${id(3)}`)
  await expect(detail.getByText("Gateway", { exact: true })).toBeVisible()
  await expect(detail.getByRole("link", { name: /^Meter/ })).toHaveCount(5)
  await detail.getByRole("button", { name: "Show all 14" }).click()
  await expect(detail.getByRole("link", { name: /^Meter/ })).toHaveCount(14)
  await expectPhoneFit(page)
  await page.goto(`${base}/${id(5)}`)
  await expect(detail.getByText(/^Cleared after 11 min/)).toBeVisible()
  await expect(detail.getByText(/^Cleared at .*, after 11 min\.$/)).toBeVisible()
  await expect(page.getByRole("button", { name: "Acknowledge alert" })).toBeVisible()
  await accessible(page)
})

test("Ask why writes the question without sending it, and is absent without the assistant", async ({ page }) => {
  await setup(page)
  const sent: string[] = []
  page.on("request", (request) => request.method() === "POST" && /assistant\/.*(messages|conversations)/.test(request.url()) && sent.push(request.url()))
  await page.goto(`${base}/${id(1)}`)
  await page.getByRole("button", { name: "Ask why" }).click()
  const panel = page.getByRole("dialog").filter({ has: page.getByRole("textbox") })
  await expect(panel.getByRole("textbox").first()).toContainText("Why was this alert raised")
  await expect(panel.getByRole("button", { name: /^Sees/ })).toContainText("Too warm — Cold room 2")
  expect(sent).toEqual([])
  await setup(page, { assistant: false })
  await page.goto(`${base}/${id(1)}`)
  await expect(page.getByRole("button", { name: "Acknowledge alert" })).toBeVisible()
  await expect(page.getByRole("button", { name: "Ask why" })).toHaveCount(0)
})

test("What I was told has what the bell had", async ({ page }) => {
  const state = await setup(page)
  await page.goto(base)
  await more(page).click()
  await page.getByRole("link", { name: "What I was told" }).click()
  await expect(page.getByRole("heading", { level: 1, name: "What I was told" })).toBeVisible()
  await expect(page.getByRole("list", { name: "What I was told, Today" }).getByRole("listitem")).toHaveCount(2)
  await expect(page.getByRole("listitem").filter({ hasText: "Unread" })).toHaveCount(1)
  const sound = page.getByRole("switch", { name: /^Sound for new alerts/ })
  const before = await sound.isChecked()
  await sound.click()
  await expect(sound).toBeChecked({ checked: !before })
  await expect(page.getByRole("link", { name: "My notifications" })).toBeVisible()
  await expectPhoneFit(page)
  await accessible(page)
  await page.getByRole("button", { name: "Mark all read" }).click()
  await expect.poll(() => state.read.at(-1)).toHaveProperty("up_to")
  await page.getByRole("link", { name: "Too warm" }).first().click()
  await expect(page).toHaveURL(`${base}/${id(1)}`)
  // A computer has the bell instead.
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.goto(`${base}/told`)
  await expect(page).toHaveURL(base)
  await expect(page.getByRole("button", { name: /^Notifications/ })).toBeVisible()
})

test("the event log reads by day and opens an event in full", async ({ page }) => {
  await setup(page)
  await page.goto(`${base}/events`)
  await expect(page.getByRole("list", { name: "Event log, Today" }).getByRole("listitem")).toContainText("Cold room 2 went above 5 °C.")
  await expect(page.getByRole("list", { name: /^Event log, / })).toHaveCount(2)
  await expectPhoneFit(page)
  await accessible(page)
  await page.getByRole("button", { name: "Too warm" }).click()
  await expect(page.getByRole("dialog").getByRole("link", { name: "Open alert" })).toBeVisible()
  await page.keyboard.press("Escape")
  await page.getByRole("button", { name: "Filters", exact: true }).click()
  await page.getByRole("dialog").getByRole("combobox", { name: "Severity" }).click()
  await page.getByRole("option", { name: "Critical (1 active)" }).click()
  await page.getByRole("button", { name: "Done" }).click()
  await expect(page.getByRole("list", { name: /^Event log, / })).toHaveCount(1)
  await page.getByRole("link", { name: "Back to Alerts" }).click()
  await expect(page).toHaveURL(base)
})

for (const size of [{ width: 320, text: false }, { width: 360, text: true }])
  test(`fits ${size.width} px${size.text ? " with text at 200%" : ""}`, async ({ page }) => {
    await page.setViewportSize({ width: size.width, height: 760 })
    if (size.text)
      await page.addInitScript(() => {
        const enlarge = () => document.documentElement?.style.setProperty("font-size", "200%")
        enlarge()
        document.addEventListener("DOMContentLoaded", enlarge)
      })
    await setup(page)
    for (const [path, shown] of [["", "Too warm — Cold room 2"], [`/${id(1)}`, "Too warm — Cold room 2"], ["/told", "What I was told"], ["/events", "Event log"]] as const) {
      await page.goto(base + path)
      await expect(page.getByText(shown).first()).toBeVisible()
      await expectPhoneFit(page)
    }
  })

test.describe("pulling a page down", () => {
  /** A finger on `selector` that moves `by` px down in steps, and lets go unless told not to. */
  const pull = (page: Page, by: number, selector = "[data-slot=phone-list]", letGo = true) =>
    page.evaluate(
      async ([by, selector, letGo]) => {
        const target = document.querySelector(selector as string)!
        const box = target.getBoundingClientRect()
        const at = (y: number) => [new Touch({ identifier: 1, target, clientX: box.x + 40, clientY: box.y + 20 + y })]
        const send = (type: string, y: number) =>
          target.dispatchEvent(new TouchEvent(type, { bubbles: true, cancelable: true, touches: type === "touchend" ? [] : at(y), changedTouches: at(y) }))
        send("touchstart", 0)
        for (let step = 1; step <= 10; step++) {
          send("touchmove", ((by as number) / 10) * step)
          await new Promise(requestAnimationFrame)
        }
        if (letGo) send("touchend", by as number)
      },
      [by, selector, letGo] as const,
    )
  const installed = (page: Page) => page.addInitScript(() => Object.defineProperty(navigator, "standalone", { value: true }))
  const mark = (page: Page) => page.locator("[data-slot=pull-to-refresh]")

  test("asks for the page again in the installed app", async ({ page }) => {
    await installed(page)
    const state = await setup(page)
    await page.goto(base)
    await expect(open(page).getByRole("listitem").first()).toContainText("8.4 °C")
    state.value = 9.12
    // Not far enough: nothing happens.
    await pull(page, 60)
    await expect(mark(page)).toHaveAttribute("data-state", "idle")
    await pull(page, 260, undefined, false)
    await expect(mark(page)).toHaveAttribute("data-state", "ready")
    await expect(mark(page)).toBeInViewport()
    await pull(page, 260)
    await expect(mark(page)).toHaveAttribute("data-state", "refreshing")
    await expect(page.getByRole("status").filter({ hasText: "Refreshing" })).toHaveCount(1)
    await expect(open(page).getByRole("listitem").first()).toContainText("9.1 °C", { timeout: 4000 })
    await expect(mark(page)).toHaveAttribute("data-state", "idle")
    // Pushing up, and pulling on a page that is scrolled, are ordinary scrolling.
    await pull(page, -200)
    await expect(mark(page)).toHaveAttribute("data-state", "idle")
    expect(state.errors).toEqual([])
  })

  test("leaves a sheet, a page with unsaved words, and a browser's tab alone", async ({ page }) => {
    await installed(page)
    await setup(page)
    await page.goto(base)
    await page.getByRole("button", { name: "Filters", exact: true }).click()
    await expect(page.getByRole("dialog", { name: "Filter alerts" })).toBeVisible()
    await pull(page, 260, "[data-slot=filter-sheet]")
    await expect(mark(page)).toHaveAttribute("data-state", "idle")
    await page.goto(`${base}/${id(1)}`)
    await expect(mark(page)).toHaveCount(1)
    await page.getByLabel("Add a comment").fill("Checking the door")
    await expect(mark(page)).toHaveCount(0)
  })

  test("is not there in a browser's tab, which reloads by itself", async ({ page }) => {
    await setup(page)
    await page.goto(base)
    await expect(open(page)).toBeVisible()
    await expect(mark(page)).toHaveCount(0)
  })
})
