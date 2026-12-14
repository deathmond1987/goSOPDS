import { test, expect } from '@playwright/test'
import { bookByTitle, expectImageLoaded, expectNoBrokenImages } from './helpers.js'

test('страница книги: метаданные, обложка и ссылки', async ({ page }) => {
  const uid = await bookByTitle(page, 'Мастер и Маргарита')
  await page.goto(`/book/${uid}`)
  await expect(page.getByRole('heading', { level: 1 })).toContainText('Мастер и Маргарита')
  await expect(page.locator('main')).toContainText('Михаил Булгаков')
  await expect(page.locator('main')).toContainText('Серия: Творения #1')
  await expect(page.locator('main')).toContainText('Жанры:')
  await expect(page.locator('main')).toContainText('fb2')
  await expect(page.getByRole('link', { name: 'Скачать', exact: true })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Скачать (архив)' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Конвертировать в EPUB', exact: true })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Конвертировать в EPUB 3', exact: true })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Конвертировать в KFX', exact: true })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Полистать' })).toBeVisible()
  await expectImageLoaded(page.locator('img[src^="/thumb/"]'))
  await expectNoBrokenImages(page)
})

test('страница книги без обложки рисует заглушку, а не битую ссылку', async ({ page }) => {
  const uid = await bookByTitle(page, 'Марс')
  await page.goto(`/book/${uid}`)
  await expect(page.getByRole('heading', { level: 1 })).toContainText('Марс')
  const img = page.locator('main img').first()
  await expect(img).toHaveAttribute('src', `/thumb/${uid}`)
  await expectImageLoaded(img)
  await expectNoBrokenImages(page)
})

test('аноним не видит кнопку полки', async ({ page }) => {
  const uid = await bookByTitle(page, 'Марс')
  await page.goto(`/book/${uid}`)
  await expect(page.getByRole('button', { name: 'На полку' })).toHaveCount(0)
})

test('ссылки ведут на рабочие маршруты выдачи', async ({ page }) => {
  const uid = await bookByTitle(page, 'Мастер и Маргарита')
  await page.goto(`/book/${uid}`)
  for (const href of [
    '/opds/v2/download/',
    '/opds/v2/convert/',
    `/read/${uid}`,
  ]) {
    await expect(page.locator(`a[href^="${href}"]`).first()).toBeVisible()
  }
})

test('несуществующая книга показывает ошибку', async ({ page }) => {
  await page.goto('/book/999999')
  await expect(page.locator('main')).toContainText('Ошибка:')
})
