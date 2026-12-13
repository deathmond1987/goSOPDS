import { test, expect } from '@playwright/test'
import { login, bookUID } from './helpers.js'

test('CSS читалки не сжимает body даже на самой странице чтения', async ({ page }) => {
  await login(page)
  const uid = await bookUID(page, 'fb2')
  await page.goto(`/book/${uid}`)
  await page.getByRole('link', { name: 'Полистать' }).click()
  await page.waitForSelector('.rpage', { timeout: 20000 })

  const css = await page.evaluate(() => document.getElementById('fb2view-style')?.textContent || '')
  expect(css).toContain('.r-scope')
  expect(css).not.toMatch(/(^|[},])\s*body\s*\{/)
  expect(await page.evaluate(() => !!document.querySelector('.viewportbind.r-scope'))).toBe(true)
  expect(await page.evaluate(() => getComputedStyle(document.body).maxWidth)).toBe('none')
})

test('уход с читалки во время загрузки не оставляет серверный CSS в head', async ({ page }) => {
  await login(page)
  const uid = await bookUID(page, 'fb2')

  await page.route('**/opds/view_html/**', async (route) => {
    await new Promise((r) => setTimeout(r, 2500))
    await route.continue()
  })

  await page.goto(`/book/${uid}`)
  await page.getByRole('link', { name: 'Полистать' }).click()
  await page.waitForURL(/\/read\//, { timeout: 10000 })
  await page.waitForTimeout(200)
  const late = page.waitForResponse((r) => r.url().includes('/opds/view_html/'), { timeout: 15000 })
  await page.goBack()
  await page.waitForURL(/\/book\//, { timeout: 10000 })
  await late
  await page.waitForTimeout(500)

  await expect
    .poll(() => page.evaluate(() => !!document.getElementById('fb2view-style')), { timeout: 3000 })
    .toBe(false)
  await expect
    .poll(() => page.evaluate(() => getComputedStyle(document.body).maxWidth), { timeout: 3000 })
    .toBe('none')
})
