import { expect, test } from '@playwright/test'

// The API refuses a form that doesn't say how long the page was open, so it must be sent.
test('the request form says how long the page was open', async ({ page }) => {
  await page.goto('/request-access/')
  const form = page.locator('form.form')
  test.skip((await form.count()) === 0, 'built without the request form')

  let sent: URLSearchParams | undefined
  await page.route('**/api/site/access-requests', async (route) => {
    sent = new URLSearchParams(route.request().postData() ?? '')
    await route.fulfill({ status: 200, contentType: 'text/html', body: 'received' })
  })
  await form.getByLabel('Name').fill('Quinn Quay')
  await form.getByLabel('Work email').fill('quinn@example.com')
  await page.waitForTimeout(500)
  await form.getByRole('button', { name: 'Send request' }).click()
  await expect(page.getByText('received')).toBeVisible()

  expect(sent?.get('name')).toBe('Quinn Quay')
  expect(sent?.get('website')).toBe('')
  expect(Number(sent?.get('form_time'))).toBeGreaterThanOrEqual(500)
})
