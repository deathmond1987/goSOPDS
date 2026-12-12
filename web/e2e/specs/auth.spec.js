import { test, expect } from '@playwright/test'
import { login, logout, clearShelf, bookByTitle } from './helpers.js'

test('аноним видит приглашение войти на полке', async ({ page }) => {
  await page.goto('/shelf')
  await expect(page.locator('main')).toContainText('Войдите, чтобы видеть свою полку')
  await expect(page.getByRole('button', { name: 'Очистить полку' })).toHaveCount(0)
})

test('неверный пароль показывает ошибку', async ({ page }) => {
  await page.goto('/login')
  await page.locator('input[autocomplete="username"]').fill('admin')
  await page.locator('input[autocomplete="current-password"]').fill('неверныйпароль')
  await page.getByRole('button', { name: 'Войти', exact: true }).click()
  await expect(page.locator('.error')).toContainText('Ошибка:')
  await expect(page).toHaveURL(/\/login/)
})

test('логин, добавление на полку, удаление и выход', async ({ page }) => {
  await login(page)
  await expect(page.locator('header')).toContainText('admin')
  await expect(page.locator('header .badge')).toContainText('admin')
  await clearShelf(page)
  await expect(page.locator('main')).toContainText('Полка пуста')

  const uid = await bookByTitle(page, 'Война и мир')
  await page.goto(`/book/${uid}`)
  await page.getByRole('button', { name: 'На полку' }).click()
  await expect(page.locator('h1')).toContainText('На полке')
  await expect(page.getByRole('button', { name: 'Убрать с полки' })).toBeVisible()

  await page.goto('/shelf')
  await expect(page.locator('main')).toContainText('Книг на полке: 1')
  await expect(page.locator('.book .title').first()).toContainText('Война и мир')

  await page.getByRole('button', { name: 'Убрать с полки' }).click()
  await expect(page.locator('main')).toContainText('Полка пуста')

  await logout(page)
  await page.goto('/shelf')
  await expect(page.locator('main')).toContainText('Войдите, чтобы видеть свою полку')
})

test('скачивание книги добавляет её на полку', async ({ page }) => {
  await login(page)
  await clearShelf(page)
  const uid = await bookByTitle(page, 'Harry Potter')
  const res = await page.request.get(`/opds/v2/download/${uid}/0/`)
  expect(res.status()).toBe(200)
  await page.goto('/shelf')
  await expect(page.locator('main')).toContainText('Книг на полке: 1')
  await expect(page.locator('.book .title').first()).toContainText('Harry Potter')
  await clearShelf(page)
})
