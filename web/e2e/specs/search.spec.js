import { test, expect } from '@playwright/test'
import { login } from './helpers.js'

test('поиск с главной страницы', async ({ page }) => {
  await page.goto('/')
  await page.locator('input[placeholder="Поиск..."]').fill('Марс')
  await page.getByRole('button', { name: 'Найти' }).click()
  await page.waitForURL(/\/search\?/)
  await expect(page.locator('main')).toContainText('Найдено:')
  await expect(page.locator('.book .title').first()).toContainText('Марс')
})

test('поиск по автору из списка авторов', async ({ page }) => {
  await page.goto('/authors')
  const link = page.locator('table.grid tbody tr').first().getByRole('link')
  await expect(link).toBeVisible()
  const name = (await link.textContent()).trim()
  await link.click()
  await page.waitForURL(/\/search\?searchtype=a/)
  await expect(page.locator('main')).toContainText('Найдено:')
  await expect(page.locator('.book .title').first()).toBeVisible()
  await expect(page.locator('.book .sub').first()).toContainText(name)
})

test('поиск с начала заголовка', async ({ page }) => {
  await page.goto('/search?searchtype=b&searchterms=' + encodeURIComponent('Война'))
  await expect(page.locator('main')).toContainText('Найдено:')
  await expect(page.locator('.book .title').first()).toContainText('Война')
})

test('пустой результат', async ({ page }) => {
  await page.goto('/search?searchtype=m&searchterms=' + encodeURIComponent('zzzнеттакойкниги'))
  await expect(page.locator('main')).toContainText('Ничего не найдено')
})

test('переход из результата на страницу книги', async ({ page }) => {
  await page.goto('/search?searchtype=m&searchterms=' + encodeURIComponent('Марс'))
  await expect(page.locator('.book .title').first()).toContainText('Марс')
  await page.locator('.book .title a').first().click()
  await page.waitForURL(/\/book\/\d+$/)
  await expect(page.getByRole('heading', { level: 1 })).toContainText('Марс')
})

test('алфавитный указатель ведёт в поиск', async ({ page }) => {
  await page.goto('/select?kind=books&lang=1')
  await expect(page.getByRole('heading', { level: 1, name: 'Поиск по первым буквам' })).toBeVisible()
  const letter = page.locator('.facets a, .chars a').first()
  await expect(letter).toBeVisible()
  await letter.click()
  await page.waitForURL(/\/(select|search)\?/)
})

test('поиск по первым буквам: строчные буквы ведут в поиск по префиксу', async ({ page }) => {
  await page.goto('/select?kind=books&lang=1')
  await page.locator('input[placeholder="Первые буквы"]').fill('м')
  await page.getByRole('button', { name: 'Применить' }).click()
  const group = (re) => page.locator('.facets a').filter({ hasText: re })
  await expect(group(/^МА$/)).toBeVisible()
  await expect(group(/^МА$/)).toHaveAttribute('href', /\/search\?searchtype=b&searchterms=/)
  await group(/^МА$/).click()
  await page.waitForURL(/\/search\?searchtype=b/)
  await expect(page.locator('.book .title').first()).toBeVisible()
})

test('поиск по первым буквам: крупная группа ведёт вглубь', async ({ page }) => {
  await login(page)
  await page.request.put('/api/admin/settings', { data: { key: 'GOSOPDS_SPLITITEMS', value: '1' } })
  try {
    await page.goto('/select?kind=books&lang=1&chars=' + encodeURIComponent('м'))
    const group = (re) => page.locator('.facets a').filter({ hasText: re })
    await expect(group(/^МА$/)).toHaveAttribute('href', /\/select\?.*chars=/)
    await group(/^МА$/).click()
    await expect(page.locator('input[placeholder="Первые буквы"]')).toHaveValue('МА')
    await expect(group(/^МАС$/)).toBeVisible()
    await expect(group(/^МАР$/)).toBeVisible()
  } finally {
    await page.request.delete('/api/admin/settings?key=GOSOPDS_SPLITITEMS')
  }
})
