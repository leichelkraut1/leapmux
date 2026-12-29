import type { Page } from '@playwright/test'

/**
 * Hold each action while a control request is new.
 *
 * The app ignores a pointer click on a request that appeared less than 600 ms ago, because the finger was on its way
 * to something else. A test clicks faster than that. Playwright calls the handler before an action when the marker is
 * visible, and then waits until the marker is gone.
 */
export async function waitOutNewRequests(page: Page): Promise<void> {
  await page.addLocatorHandler(page.locator('[data-new-request]').first(), async () => {})
}
