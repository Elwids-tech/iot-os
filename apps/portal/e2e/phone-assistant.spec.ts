import { test, expect, type Page } from "@playwright/test"
import { mockAssistant, mockRun, type MockConversation } from "./assistant-mock"
import { accessible, base as alertsPath, id, org, setup } from "./support/alerts-mock"
import { expectPhoneFit } from "./support/phone-fit"

/* The assistant on a phone (spec 056, US7): a tab of its own, with the message box always in sight. */

const at = `/organizations/${org}/assistant`
const box = (page: Page) => page.getByLabel("Message the assistant")
const tabs = (page: Page) => page.getByRole("navigation", { name: "Main", exact: true })
const tab = (page: Page, name: string | RegExp) => tabs(page).getByRole("link", { name })
/** A phone lays its keyboard over the page: only the visible part gets smaller. */
const keyboard = (page: Page, height: number, top = 0) =>
  page.evaluate(
    ([height, top]) => {
      for (const [key, value] of Object.entries({ height, offsetTop: top, pageTop: top })) Object.defineProperty(window.visualViewport!, key, { configurable: true, get: () => value })
      window.visualViewport!.dispatchEvent(new Event("resize"))
    },
    [height, top],
  )
const talk = (): MockConversation[] => [
  { id: "c1", title: "Why is cold room 2 warm?", runs: [mockRun("r1", "Why is cold room 2 warm?", "The door has been open since 14:09.")] },
  { id: "c2", title: "Energy last week", runs: [mockRun("r2", "How much energy did line 1 use?", Array.from({ length: 30 }, (_, index) => `Day ${index + 1}: 410 kWh.`).join("\n\n"))] },
]

test.use({ viewport: { width: 390, height: 844 }, hasTouch: true })

test("the welcome has work to start, and the message box at the bottom", async ({ page }) => {
  const state = await setup(page)
  await mockAssistant(page, { conversations: talk() })
  await page.goto(at)
  await expect(page.getByRole("heading", { name: "What can I help with?" })).toBeVisible()
  await expect(box(page)).toBeInViewport({ ratio: 1 })
  const bar = (await tabs(page).boundingBox())!
  expect((await box(page).boundingBox())!.y).toBeGreaterThan(bar.y - 220)
  await expect(page.getByText(/^What you send.* goes to OpenAI/)).toBeVisible()
  await expectPhoneFit(page)
  await accessible(page)
  // The header is one row, and both are one tap away (FR-035).
  await expect(page.getByRole("button", { name: "New conversation" })).toBeDisabled()
  await page.getByRole("button", { name: "All conversations" }).click()
  const list = page.getByRole("navigation", { name: "Conversations" })
  await expect(list.getByRole("button", { name: /Energy last week/ })).toBeVisible()
  await expectPhoneFit(page)
  await accessible(page)
  await list.getByRole("button", { name: /Energy last week/ }).click()
  await expect(page.getByText("Day 30: 410 kWh.")).toBeAttached()
  await expect(box(page)).toBeInViewport({ ratio: 1 })
  await page.getByRole("button", { name: "New conversation" }).click()
  await expect(page.getByRole("heading", { name: "What can I help with?" })).toBeVisible()
  expect(state.errors).toEqual([])
})

test("renaming and deleting a conversation are under More actions", async ({ page }) => {
  const state = await setup(page)
  const { conversations } = await mockAssistant(page, { conversations: talk() })
  await page.goto(`${at}/c1`)
  await expect(page.getByText("The door has been open since 14:09.")).toBeVisible()
  await page.getByRole("button", { name: "More actions" }).click()
  await page.getByRole("button", { name: "Rename conversation" }).click()
  await page.getByLabel("Name", { exact: true }).fill("Cold room 2")
  await page.getByRole("button", { name: "Rename", exact: true }).click()
  await expect.poll(() => conversations[0].title).toBe("Cold room 2")
  await page.getByRole("button", { name: "More actions" }).click()
  await page.getByRole("button", { name: "Delete conversation" }).click()
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete conversation" }).click()
  await expect(page.getByRole("heading", { name: "What can I help with?" })).toBeVisible()
  expect(conversations.map((one) => one.id)).toEqual(["c2"])
  expect(state.errors).toEqual([])
})

test("an answer that finishes while the person is elsewhere is there on return", async ({ page }) => {
  const state = await setup(page)
  const { conversations } = await mockAssistant(page, { conversations: talk() })
  await page.goto(at)
  await box(page).fill("Is someone loading the room?")
  await page.getByRole("button", { name: "Send message" }).click()
  await expect(page.getByRole("region", { name: "Conversation" })).toContainText("Is someone loading the room?")
  await tab(page, "Devices").click()
  await expect(page.getByRole("heading", { level: 1, name: "Devices" })).toBeVisible()
  Object.assign(conversations[0].runs!.at(-1)!, { status: "completed", answer: "Yes, since 14:20." })
  await tab(page, "Assistant").click()
  await expect(page.getByText("Yes, since 14:20.")).toBeVisible()
  await expect(page.getByRole("region", { name: "Conversation" })).toContainText("Is someone loading the room?")
  expect(state.errors).toEqual([])
})

test("with the keyboard open the message box stands above it and the tab bar makes way", async ({ page }) => {
  const state = await setup(page)
  await mockAssistant(page, { conversations: talk() })
  await page.goto(`${at}/c2`)
  await expect(page.getByText("Day 30: 410 kWh.")).toBeAttached()
  await box(page).focus()
  await keyboard(page, 500)
  await expect(tabs(page)).toBeHidden()
  const above = async (bottom: number, top = 0) => {
    const area = (await box(page).boundingBox())!
    const header = (await page.getByRole("heading", { level: 1 }).boundingBox())!
    expect(area.y + area.height).toBeLessThanOrEqual(bottom)
    expect(area.y).toBeGreaterThan(header.y)
    expect(header.y).toBeGreaterThanOrEqual(top)
  }
  await expect(async () => above(500)).toPass()
  await box(page).fill("One line\nand another\nand a third")
  await above(500)
  // iOS also moves the visible part down the page.
  await keyboard(page, 500, 120)
  await expect(async () => above(620, 120)).toPass()
  await box(page).fill("")
  await box(page).blur()
  await keyboard(page, 844)
  await expect(tabs(page)).toBeVisible()
  await expect(box(page)).toBeInViewport({ ratio: 1 })
  expect(state.errors).toEqual([])
})

test("asking from an alert opens over it, keeps the box above the keyboard, and closes back to it", async ({ page }) => {
  const state = await setup(page)
  await mockAssistant(page, { conversations: [] })
  await page.goto(`${alertsPath}/${id(1)}`)
  await page.getByRole("button", { name: "Ask why" }).click()
  const panel = page.getByRole("dialog", { name: "Assistant" })
  const field = panel.getByLabel("Message the assistant")
  await expect(field).toBeVisible()
  await field.focus()
  await keyboard(page, 480)
  await expect(async () => {
    const area = (await field.boundingBox())!
    expect(area.y + area.height).toBeLessThanOrEqual(480)
  }).toPass()
  await expect(panel.getByRole("button", { name: "Send message" })).toBeInViewport()
  await keyboard(page, 844)
  await page.keyboard.press("Escape")
  await expect(panel).toHaveCount(0)
  await expect(page).toHaveURL(new RegExp(`${id(1)}$`))
  expect(state.errors).toEqual([])
})

test("text at 200% and the narrowest phone leave room for the conversation", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 })
  const state = await setup(page)
  await mockAssistant(page, { conversations: talk() })
  await page.goto(`${at}/c1`)
  await expectPhoneFit(page)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.addStyleTag({ content: "html{font-size:200%!important}" })
  await expect(box(page)).toBeInViewport({ ratio: 1 })
  await expectPhoneFit(page)
  expect(state.errors).toEqual([])
})
