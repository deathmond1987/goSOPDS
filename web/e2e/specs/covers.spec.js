import { test, expect } from '@playwright/test'
import { bookByTitle, expectImageLoaded } from './helpers.js'

test('обложка книги отдаётся сервером и рендерится', async ({ page }) => {
  const uid = await bookByTitle(page, 'Мастер и Маргарита')
  const res = await page.request.get(`/cover/${uid}`)
  expect(res.status()).toBe(200)
  expect(res.headers()['content-type']).toContain('image/')
  await page.goto(`/book/${uid}`)
  await expectImageLoaded(page.locator('img[src^="/thumb/"]'))
})

test('у книги без обложки /cover отдаёт 404, а /thumb заглушку', async ({ page }) => {
  const uid = await bookByTitle(page, 'Марс')
  const cover = await page.request.get(`/cover/${uid}`)
  expect(cover.status()).toBe(404)
  const thumb = await page.request.get(`/thumb/${uid}`)
  expect(thumb.status()).toBe(200)
  expect(thumb.headers()['content-type']).toBe('image/jpeg')
  const body = await thumb.body()
  expect(body.length).toBeGreaterThan(0)
  expect(body.subarray(0, 3).toString('hex')).toBe('ffd8ff')
})

test('список каталога рисует обложки', async ({ page }) => {
  await page.goto('/catalog')
  const img = page.locator('main img[src^="/thumb/"]').first()
  await expectImageLoaded(img)
  const src = await img.getAttribute('src')
  const res = await page.request.get(src)
  expect(res.status()).toBe(200)
  expect(res.headers()['content-type']).toContain('image/')
})