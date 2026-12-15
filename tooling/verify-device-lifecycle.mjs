import assert from "node:assert/strict"
import { randomUUID } from "node:crypto"

// Runs against the disposable simulator stack through the real rendered UI.
export async function verifyLifecycle({
  page,
  expect,
  api,
  apiPath,
  deviceUUID,
  shot,
  healthy,
  theme,
}) {
  const path = `${apiPath}/${deviceUUID}`
  const initial = (await api("GET", path)).data
  const originalDraft = initial.draft
  const configuration = initial.applied_configuration_uuid
  const revisionCount = initial.configurations.length
  const operationURL = new RegExp(`/devices/${deviceUUID}/operations/`)
  const deviceURL = new RegExp(`/devices/${deviceUUID}$`)
  const button = (name) => page.getByRole("button", { name, exact: true })
  // The lifecycle actions are in the device's own menu; what a request is waiting for
  // shows under the page header.
  const item = (name) => page.getByRole("menuitem", { name: new RegExp("^" + name) })
  async function choose(name) {
    await button("Device actions").click()
    await item(name).click()
  }
  async function offers(name, { enabled = true, timeout = 20000 } = {}) {
    await expect(async () => {
      if (!(await page.getByRole("menu").isVisible())) await button("Device actions").click()
      await expect(item(name)).toBeVisible({ timeout: 1000 })
      const disabled = (await item(name).getAttribute("aria-disabled")) === "true"
      assert.equal(disabled, !enabled, `${name} is ${disabled ? "disabled" : "enabled"}`)
    }).toPass({ timeout })
    await page.keyboard.press("Escape")
    await expect(page.getByRole("menu")).toHaveCount(0)
  }
  await page.getByRole("tab", { name: "Overview", exact: true }).click()
  await choose("Deactivate device")
  await expect(page.getByRole("alertdialog")).toContainText(
    "Unsent commands will be cancelled",
  )
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "Cancel", exact: true })
    .click()
  assert.equal(
    (await api("GET", path)).data.deployment_generation,
    initial.deployment_generation,
  )

  // Accept the POST, lose its response, then fail status reads temporarily.
  let failures = true
  await page.route(operationURL, async (route) =>
    failures
      ? route.fulfill({ status: 503, json: { message: "Test interruption" } })
      : route.continue(),
  )
  await page.route(
    new RegExp(`/devices/${deviceUUID}/lifecycle$`),
    async (route) => {
      await route.fetch()
      await route.abort("failed")
    },
    { times: 1 },
  )
  await choose("Deactivate device")
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "Deactivate device", exact: true })
    .click()
  await expect(page.getByRole("alertdialog")).toHaveCount(0)
  await offers("Deactivating…", { enabled: false })
  await expect
    .poll(async () => (await api("GET", path)).data.lifecycle, {
      timeout: 20000,
    })
    .toBe("deactivated")
  await offers("Deactivating…", { enabled: false })
  failures = false
  await offers("Resume device")
  await expect(
    page.getByText("Deactivated", { exact: true }).first(),
  ).toBeVisible()
  await shot("devices-lifecycle-inactive-desktop-light")
  await healthy()
  const stopped = (await api("GET", path + "/measurements/latest")).data
  assert.ok(stopped.length && stopped.every((r) => r.quality === "inactive"))

  // A changed saved draft must not become the resumed immutable snapshot.
  const inactive = (await api("GET", path)).data
  await api("PUT", path + "/configuration", {
    ...originalDraft,
    mappings: [],
    draft_revision: inactive.draft_revision,
  })
  const stale = (await api("GET", path)).data
  let hold = true,
    captured = false
  await page.route(deviceURL, async (route) => {
    if (route.request().method() !== "GET" || captured) return route.continue()
    captured = true
    while (hold) await new Promise((resolve) => setTimeout(resolve, 25))
    await route.fulfill({ json: { data: stale } })
  })
  await choose("Resume device")
  await expect(page.getByRole("alertdialog")).toContainText(
    "Saved draft changes will not be applied",
  )
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "Resume device", exact: true })
    .click()
  await offers("Deactivate device")
  hold = false
  await page.unroute(deviceURL)
  await offers("Deactivate device")
  const resumed = (await api("GET", path)).data
  assert.equal(resumed.applied_configuration_uuid, configuration)
  assert.equal(resumed.configurations.length, revisionCount)
  assert.deepEqual(resumed.draft.mappings, [])
  await expect
    .poll(
      async () => {
        const readings = (await api("GET", path + "/measurements/latest")).data
        return readings.some(
          (r) =>
            r.quality === "good" &&
            Date.parse(r.received_at) >
              Date.parse(resumed.operation.completed_at),
        )
      },
      { timeout: 15000 },
    )
    .toBe(true)
  await api("PUT", path + "/configuration", {
    ...originalDraft,
    draft_revision: resumed.draft_revision,
  })

  // A request that never reached the API stays unresolved, even after 60s.
  const current = (await api("GET", path)).data
  await page.evaluate(
    ({ key, request }) => sessionStorage.setItem(key, JSON.stringify(request)),
    {
      key: `device-lifecycle:${apiPath.split("/")[4]}:${deviceUUID}`,
      request: {
        operation_uuid: randomUUID(),
        target_state: "inactive",
        expected_generation: current.deployment_generation,
        submitted_at: new Date(Date.now() - 65000).toISOString(),
      },
    },
  )
  await page.reload()
  await expect(page.getByText(/Confirmation delayed/)).toBeVisible()
  await offers("Deactivating…", { enabled: false })
  await expect(button("Retry the same request")).toBeVisible()
  await button("Retry the same request").click()
  await offers("Resume device")
  await theme("dark")
  await page.setViewportSize({ width: 390, height: 844 })
  // By keyboard: phones keep the menu behind "More actions".
  await button("More actions").focus()
  await page.keyboard.press("Enter")
  await button("Device actions").focus()
  await page.keyboard.press("Enter")
  await item("Resume device").focus()
  await page.keyboard.press("Enter")
  await expect(page.getByRole("alertdialog")).toBeVisible()
  await shot("devices-lifecycle-confirm-mobile-dark")
  await healthy()
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "Resume device", exact: true })
    .click()
  await page.setViewportSize({ width: 1440, height: 1000 })
  await offers("Deactivate device")
  await theme("light")
  await page.unroute(operationURL)
  console.log(
    "PASS lifecycle toggles without reload, cancel, lost response, failed status recovery, retained snapshot, stale reads, delayed confirmation, idempotent retry, mobile dark keyboard and accessibility",
  )
}
