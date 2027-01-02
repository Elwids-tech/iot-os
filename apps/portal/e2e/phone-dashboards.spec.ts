import { test, expect, type Page } from "@playwright/test"
import { accessible } from "./support/alerts-mock"
import { boards, dashboardsPath, kindIds, kindsPath, setupDashboards } from "./support/dashboards-mock"
import { expectPhoneFit } from "./support/phone-fit"

/* Dashboards on a phone (spec 056, US6): starred ones first, and small panels two to a row. */

/** A section of the list, by its heading; without one, every row. */
const list = (page: Page, name: string) => page.getByRole("list", { name: name === "Dashboards" ? name : `Dashboards, ${name}`, exact: true })
const names = (page: Page, name: string) => list(page, name).getByRole("link").allTextContents()
const more = async (page: Page) => {
  await page.getByRole("button", { name: "More actions" }).click()
  return page.getByRole("dialog", { name: "More actions" })
}
/** Where each panel stands on the page. */
const places = (page: Page) =>
  page.evaluate(
    (ids) =>
      Object.fromEntries(
        ids.map((id) => {
          const { x, y, width, height } = document.getElementById(`panel-${id}`)!.parentElement!.getBoundingClientRect()
          return [id, { x: Math.round(x), y: Math.round(y + scrollY), width: Math.round(width), height: Math.round(height) }]
        }),
      ),
    kindIds,
  )

test.use({ viewport: { width: 390, height: 844 }, hasTouch: true })

test("starred dashboards come first, and a star moves one there", async ({ page }) => {
  const state = await setupDashboards(page)
  await page.goto(dashboardsPath)
  const long = boards()[2].name
  await expect.poll(() => names(page, "Starred")).toEqual(["Cold chain", long])
  expect(await names(page, "Other dashboards")).toEqual(["Energy by line", "Office air"])
  await expect(list(page, "Starred").getByRole("listitem").first()).toContainText("Opened 10 h ago · Cold store")
  await expect(list(page, "Other dashboards").getByRole("listitem").nth(1)).toContainText("Not opened yet · Restricted")
  await expectPhoneFit(page)
  await accessible(page)
  await page.getByRole("button", { name: "Star Energy by line" }).click()
  await expect.poll(() => names(page, "Starred")).toEqual(["Energy by line", "Cold chain", long])
  expect(state.changes).toEqual(["PUT /dashboards/energy/star"])
  await list(page, "Starred").getByRole("link", { name: "Cold chain" }).click()
  await expect(page).toHaveURL(new RegExp(`${kindsPath}$`))
  expect(state.errors).toEqual([])
})

test("views, search, filters, folders, sorting and archived dashboards stay", async ({ page }) => {
  const state = await setupDashboards(page)
  await page.goto(dashboardsPath)
  const views = page.getByRole("radiogroup", { name: "View" })
  await expect(views.getByRole("radio")).toHaveText([/^All\s*4$/, /^Starred\s*2$/, /^Recently viewed\s*3$/, /^Created by me\s*4$/])
  // One heading over every row would say nothing.
  await views.getByRole("radio", { name: /^Starred/ }).click()
  await expect(list(page, "Dashboards").getByRole("listitem")).toHaveCount(2)
  await expect(page.getByRole("heading", { name: "Starred" })).toHaveCount(0)
  await views.getByRole("radio", { name: /^All/ }).click()

  await page.getByRole("button", { name: "Search dashboards" }).click()
  await page.getByRole("searchbox", { name: "Search dashboards" }).fill("office")
  await expect.poll(() => names(page, "Dashboards")).toEqual(["Office air"])
  await page.getByRole("button", { name: "Cancel" }).click()

  await page.getByRole("button", { name: "Filters", exact: true }).click()
  const sheet = page.getByRole("dialog", { name: "Filter dashboards" })
  for (const filter of ["Folder", "Tags", "Device", "Archived"]) await expect(sheet.getByRole("combobox", { name: filter })).toBeVisible()
  await expectPhoneFit(page)
  await page.keyboard.press("Escape")

  await (await more(page)).getByRole("button", { name: /^Sort: Opened most recently first/ }).click()
  await page.getByRole("radio", { name: "Name, A to Z" }).click()
  await page.getByRole("button", { name: "Done" }).click()
  await page.keyboard.press("Escape")
  await expect(page).toHaveURL(/sort=name/)

  await page.getByRole("button", { name: "Show archived dashboards" }).click()
  await expect(page.getByRole("listitem").filter({ hasText: "Line 2 in 2025" })).toContainText("Archived")
  expect(state.errors).toEqual([])
})

test("everything that can be done with a dashboard is under Select, and making one under More actions", async ({ page }) => {
  const state = await setupDashboards(page)
  await page.goto(dashboardsPath)
  const listed = await more(page)
  for (const name of ["New dashboard", "From template…", "From device profile…", "Import JSON…"]) await expect(listed.getByRole("button", { name })).toBeVisible()
  await listed.getByRole("button", { name: "Select" }).click()
  await expect(page.getByRole("navigation", { name: "Main", exact: true })).toBeVisible()
  await page.getByRole("checkbox", { name: /Energy by line/ }).click()
  await expectPhoneFit(page)
  await page.getByRole("button", { name: "Actions for 1 dashboard" }).click()
  await expect(page.getByRole("menuitem")).toHaveText(["Share", "Duplicate", "Settings", "Move to folder", "Export JSON", "Archive", "Delete"])
  await page.keyboard.press("Escape")
  await page.getByRole("checkbox", { name: /Office air/ }).click()
  await page.getByRole("button", { name: "Actions for 2 dashboards" }).click()
  await expect(page.getByRole("menuitem")).toHaveText(["Export JSON", "Archive", "Delete"])
  await page.getByRole("menuitem", { name: "Archive" }).click()
  await expect(page.getByRole("link", { name: "Office air" })).toHaveCount(0)
  expect([...state.changes].sort()).toEqual(["POST /dashboards/energy/archive", "POST /dashboards/office/archive"])
  await page.getByRole("button", { name: "Stop selecting" }).click()
  await expect(page.getByRole("heading", { level: 1, name: "Dashboards" })).toBeVisible()
  expect(state.errors).toEqual([])
})

test("an organization without dashboards says what to do, to those who can", async ({ page }) => {
  const state = await setupDashboards(page, { boards: [] })
  await page.goto(dashboardsPath)
  await expect(page.getByText("No dashboards yet")).toBeVisible()
  await expect(page.getByRole("button", { name: "New dashboard" })).toBeVisible()
  await expectPhoneFit(page)
  expect(state.errors).toEqual([])
})

test("a person who may only look is offered nothing else", async ({ page }) => {
  const list = boards().map((one) => ({ ...one, abilities: { edit: false, share: false, delete: false } }))
  await setupDashboards(page, { boards: list, create: false, manage: false })
  await page.goto(dashboardsPath)
  await expect(page.getByRole("link", { name: "Cold chain" })).toBeVisible()
  const listed = await more(page)
  await expect(listed.getByRole("button", { name: /^(New dashboard|From|Import)/ })).toHaveCount(0)
  await page.goto(kindsPath)
  const actions = await more(page)
  for (const name of ["Copy link", "Kiosk", "Context panel", "Export JSON", "Version history"]) await expect(actions.getByRole("button", { name })).toBeVisible()
  await expect(actions.getByRole("button", { name: /^(Share|Duplicate|Archive|Delete)$/ })).toHaveCount(0)
  await expect(actions.getByText("Editing needs a larger screen")).toHaveCount(0)
})

for (const width of [320, 360, 390])
  test(`every kind of panel can be read at ${width} px, small ones two to a row`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 })
    const state = await setupDashboards(page)
    const saved = JSON.stringify(state.boards.find((one) => one.uuid === "kinds")!.layouts)
    await page.goto(kindsPath)
    await expect(page.getByRole("img", { name: "Temperature gauge" }).first()).toBeVisible()
    await expect(page.getByRole("switch", { name: /Power/ })).toBeVisible()
    await expect(page.getByText("Close the door, then call the plant room.")).toBeVisible()
    await expect.poll(async () => (await places(page))["gauge-2"].x).toBeGreaterThan(width / 2 - 1)
    const at = await places(page)
    const beside = (a: string, b: string) => {
      expect(at[a].y, `${a} and ${b} share a row`).toBe(at[b].y)
      expect(at[a].height).toBe(at[b].height)
      expect(at[a].x).toBeLessThan(at[b].x)
      expect(Math.abs(at[a].width - at[b].width)).toBeLessThanOrEqual(1)
    }
    beside("gauge-1", "gauge-2")
    beside("stat-2", "stat-3")
    // The odd one out and everything that is not one figure take the whole width.
    const full = at.chart.width
    for (const id of kindIds.filter((one) => !["gauge-1", "gauge-2", "stat-2", "stat-3"].includes(one))) expect(at[id].width, id).toBe(full)
    // In the order a computer reads them, none over another.
    const order = kindIds.map((id) => at[id].y)
    expect(order).toEqual([...order].sort((a, b) => a - b))
    // The dial, its value and its ends are all inside the panel.
    const cut = await page.locator("#panel-gauge-1 [data-slot=widget-body]").evaluate((body) => body.scrollHeight - body.clientHeight > 1 || body.scrollWidth - body.clientWidth > 1)
    expect(cut).toBe(false)
    await expectPhoneFit(page)
    expect(JSON.stringify(state.boards.find((one) => one.uuid === "kinds")!.layouts)).toBe(saved)
    expect(state.changes.filter((one) => !one.endsWith("/star"))).toEqual([])
    expect(state.errors).toEqual([])
  })

test("with text at 200% each panel takes the whole width and nothing leaves the screen", async ({ page }) => {
  const state = await setupDashboards(page)
  await page.goto(kindsPath)
  await page.addStyleTag({ content: "html{font-size:200%!important}" })
  await expect(page.getByRole("img", { name: "Temperature gauge" }).first()).toBeVisible()
  await expect.poll(async () => { const at = await places(page); return at["gauge-1"].width === at.chart.width }).toBe(true)
  await expectPhoneFit(page)
  await page.getByRole("button", { name: /^Time range/ }).click()
  await expect(page.getByRole("dialog", { name: "Time range" }).getByRole("radio", { name: "Last 24 hours" })).toBeVisible()
  await expectPhoneFit(page)
  await page.goto(dashboardsPath)
  await page.addStyleTag({ content: "html{font-size:200%!important}" })
  await expect(page.getByRole("link", { name: "Cold chain" })).toBeVisible()
  await expectPhoneFit(page)
  expect(state.errors).toEqual([])
})

for (const theme of ["dark", "light"])
  test(`the list, a dashboard and its time range pass the accessibility check in ${theme}`, async ({ page }) => {
    await page.addInitScript((value) => localStorage.setItem("theme", value), theme)
    const state = await setupDashboards(page)
    await page.goto(dashboardsPath)
    await expect(page.getByRole("link", { name: "Cold chain" })).toBeVisible()
    await accessible(page)
    await page.goto(kindsPath)
    await expect(page.getByRole("img", { name: "Temperature gauge" }).first()).toBeVisible()
    await accessible(page)
    await page.getByRole("button", { name: /^Time range/ }).click()
    await expect(page.getByRole("dialog", { name: "Time range" })).toBeVisible()
    await accessible(page)
    expect(state.errors).toEqual([])
  })

test("one sheet holds every time control, and a custom range", async ({ page }) => {
  const state = await setupDashboards(page)
  await page.goto(kindsPath)
  const open = page.getByRole("button", { name: /^Time range/ })
  await open.click()
  const sheet = page.getByRole("dialog", { name: "Time range" })
  await expect(sheet.getByRole("radio")).toHaveCount(8)
  for (const name of ["Previous interval", "Next interval", "Zoom out", "Compare previous period", "Refresh dashboard", "Apply time range"]) await expect(sheet.getByRole("button", { name })).toBeVisible()
  await expect(sheet.getByRole("combobox", { name: "Auto refresh" })).toBeVisible()
  await expectPhoneFit(page)
  // A quick range applies at once, and the sheet stays for the next choice.
  await sheet.getByRole("radio", { name: "Last 24 hours" }).click()
  await expect(page).toHaveURL(/range=24h/)
  await sheet.getByLabel("From", { exact: true }).fill("2027-01-01T08:00")
  await sheet.getByLabel("To", { exact: true }).fill("2027-01-01T07:00")
  await sheet.getByRole("button", { name: "Apply time range" }).click()
  await expect(sheet.getByRole("alert")).toBeVisible()
  await sheet.getByLabel("To", { exact: true }).fill("2027-01-01T10:00")
  await sheet.getByRole("button", { name: "Apply time range" }).click()
  await expect(sheet).toHaveCount(0)
  await expect(open).toBeFocused()
  await expect(open).toContainText("to")
  await open.click()
  await sheet.getByRole("button", { name: "Back to latest" }).click()
  await sheet.getByRole("button", { name: "Done" }).click()
  await expect(open).toContainText("Last 6 hours")
  expect(state.errors).toEqual([])
})

test("star, share, full screen and the rest are in the header", async ({ page }) => {
  const state = await setupDashboards(page)
  await page.goto(kindsPath)
  await expect(page.getByRole("button", { name: "Star dashboard" })).toHaveAttribute("aria-pressed", "true")
  await page.getByRole("button", { name: "Star dashboard" }).click()
  await expect(page.getByRole("button", { name: "Star dashboard" })).toHaveAttribute("aria-pressed", "false")
  const listed = await more(page)
  await expect(listed.getByRole("button")).toHaveText(["Share", "Copy link", "Kiosk", "Context panel", "Duplicate", "Export JSON", "Version history", "Archive", "Delete", "Ask the assistant", "Help"])
  await expect(listed.getByText("Editing needs a larger screen")).toBeVisible()
  await expectPhoneFit(page)
  await listed.getByRole("button", { name: "Kiosk" }).click()
  await expect(page.getByRole("region", { name: "Cold chain, kiosk" })).toBeVisible()
  await expect(page.getByRole("navigation", { name: "Main", exact: true })).toHaveCount(0)
  await page.getByRole("button", { name: "Exit kiosk" }).click()
  await (await more(page)).getByRole("button", { name: "Share" }).click()
  await expect(page.getByRole("dialog", { name: /Share/ })).toBeVisible()
  await page.keyboard.press("Escape")
  // The name still switches to another dashboard.
  await page.getByRole("button", { name: "Cold chain" }).click()
  await page.getByRole("option", { name: /Energy by line/ }).click()
  await expect(page).toHaveURL(/dashboards\/energy$/)
  expect(state.errors).toEqual([])
})
