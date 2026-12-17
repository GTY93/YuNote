import { expect, type Page } from '@playwright/test'

export const BASE = process.env.YN_BASE_URL || 'http://127.0.0.1:8098'

/** Opens "/" like a user and returns the generated slug. */
export async function openNewNote(page: Page): Promise<string> {
  await page.goto('/')
  await page.waitForURL(/\/[a-z0-9]{12}$/)
  return new URL(page.url()).pathname.slice(1)
}

/** Waits until the toolbar reports the server-confirmed saved state. */
export async function waitSaved(page: Page, timeout = 10_000): Promise<void> {
  await expect(page.getByTestId('save-status')).toHaveAttribute('data-status', 'saved', { timeout })
}

export async function expectStatus(page: Page, status: string, timeout = 10_000): Promise<void> {
  await expect(page.getByTestId('save-status')).toHaveAttribute('data-status', status, { timeout })
}

export async function grantClipboard(page: Page): Promise<void> {
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write'], { origin: BASE })
}

export async function readClipboard(page: Page): Promise<string> {
  return page.evaluate(() => navigator.clipboard.readText())
}
