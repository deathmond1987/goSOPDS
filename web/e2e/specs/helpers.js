import { expect } from '@playwright/test'

export const ADMIN_USER = process.env.E2E_USER || 'admin'
export const ADMIN_PASS = process.env.E2E_PASS || 'secret123'

export const resourceError = /Failed to load resource/

export function watchErrors(page) {
  const pageErrors = []
  const consoleErrors = []
  page.on('pageerror', (e) => pageErrors.push(String(e)))
  page.on('console', (m) => {
    if (m.type() === 'error') consoleErrors.push(m.text())
  })
  return { pageErrors, consoleErrors }
}

export async function login(page, user = ADMIN_USER, pass = ADMIN_PASS) {
  await page.goto('/login')
  await page.locator('input[autocomplete="username"]').fill(user)
  await page.locator('input[autocomplete="current-password"]').fill(pass)
  await page.getByRole('button', { name: 'Войти', exact: true }).click()
  await page.waitForURL(/\/shelf/)
}

export async function logout(page) {
  await page.getByRole('button', { name: 'Выйти' }).click()
  await page.getByRole('navigation').getByRole('link', { name: 'Войти' }).waitFor()
}

export async function bookUID(page, ext) {
  const res = await page.request.get('/api/books?limit=60')
  const data = await res.json()
  const hit = data.items.find((b) => b.ext === ext)
  if (!hit) throw new Error(`no book with ext ${ext}`)
  return hit.uid
}

export async function anyBookUID(page) {
  const res = await page.request.get('/api/books?limit=1')
  const data = await res.json()
  return data.items[0].uid
}

export async function bookByTitle(page, title) {
  const res = await page.request.get('/api/books?limit=60')
  const data = await res.json()
  const hit = data.items.find((b) => b.title === title)
  if (!hit) throw new Error(`no book titled ${title}`)
  return hit.uid
}

export async function clearShelf(page) {
  await page.goto('/shelf')
  const btn = page.getByRole('button', { name: 'Очистить полку' })
  if (await btn.isVisible().catch(() => false)) await btn.click()
}

export async function expectImageLoaded(locator) {
  await locator.scrollIntoViewIfNeeded()
  await expect(locator).toBeVisible()
  await expect
    .poll(async () => locator.evaluate((img) => img.complete && img.naturalWidth > 0))
    .toBe(true)
}

export async function autoScroll(page) {
  await page.evaluate(async () => {
    const step = Math.max(window.innerHeight, 200)
    for (let y = 0; y < document.documentElement.scrollHeight; y += step) {
      window.scrollTo(0, y)
      await new Promise((resolve) => setTimeout(resolve, 40))
    }
    window.scrollTo(0, 0)
  })
}

export async function expectNoBrokenImages(page, timeout = 20000) {
  await autoScroll(page)
  await expect
    .poll(
      async () =>
        page.evaluate(() =>
          Array.from(document.images)
            .filter((img) => img.complete && img.naturalWidth === 0)
            .map((img) => img.getAttribute('src'))
        ),
      { timeout }
    )
    .toEqual([])
}

export async function coverlessBookUID(page, limit = 60) {
  const res = await page.request.get(`/api/books?limit=${limit}`)
  const data = await res.json()
  for (const book of data.items) {
    await page.request.get(`/thumb/${book.uid}`)
    const cover = await page.request.get(`/cover/${book.uid}`)
    if (cover.status() === 404) return book.uid
  }
  throw new Error('no coverless book found')
}
