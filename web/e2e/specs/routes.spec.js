import { test, expect } from '@playwright/test'
import { watchErrors, resourceError, anyBookUID, bookByTitle, expectNoBrokenImages } from './helpers.js'

const publicRoutes = (uid) => [
  ['/', /Книг:/],
  ['/search?searchtype=m&searchterms=' + encodeURIComponent('Марс'), /Найдено:/],
  ['/catalog', /Каталог/],
  [`/book/${uid}`, /Скачать/],
  ['/authors', /Авторы/],
  ['/series', /Серии/],
  ['/genres', /Жанры/],
  ['/select?kind=books&lang=1', /Поиск по первым буквам/],
  ['/login', /Вход/],
  ['/shelf', /Полка/],
]

test('публичные маршруты рендерятся без console-ошибок', async ({ page }) => {
  const { pageErrors, consoleErrors } = watchErrors(page)
  const uid = await anyBookUID(page)
  for (const [path, re] of publicRoutes(uid)) {
    await page.goto(path)
    await expect(page.locator('main')).toContainText(re)
  }
  expect(pageErrors).toEqual([])
  expect(consoleErrors.filter((t) => !resourceError.test(t))).toEqual([])
})

test('favicon подключён и отдаётся', async ({ page }) => {
  await page.goto('/')
  await expect(page.locator('link[rel="icon"]')).toHaveAttribute('href', '/static/images/favicon.ico')
  const resp = await page.request.get('/static/images/favicon.ico')
  expect(resp.status()).toBe(200)
  expect(resp.headers()['content-type']).toBe('image/x-icon')
})

test('меню ведёт на все разделы', async ({ page }) => {
  await page.goto('/')
  for (const [label, href] of [
    ['Главная', '/'],
    ['Каталог', '/catalog'],
    ['Поиск', '/search'],
    ['Авторы', '/authors'],
    ['Серии', '/series'],
    ['Жанры', '/genres'],
    ['Войти', '/login'],
  ]) {
    const link = page.getByRole('link', { name: label, exact: true })
    await expect(link).toHaveAttribute('href', href)
  }
})

test('неизвестный маршрут показывает заглушку', async ({ page }) => {
  await page.goto('/nope')
  await expect(page.locator('main')).toContainText('Страница не найдена')
})

test('/admin без сессии не роняет страницу', async ({ page }) => {
  const { pageErrors } = watchErrors(page)
  await page.goto('/admin')
  await expect(page.getByRole('heading', { level: 1, name: 'Админка' })).toBeVisible()
  await expect(page.locator('main')).toContainText('Нужно войти, чтобы открыть админку')
  await expect(page.getByRole('button', { name: 'Настройки', exact: true })).toHaveCount(0)
  expect(pageErrors).toEqual([])
})

test('обновление страницы по deep link работает', async ({ page }) => {
  await page.goto('/genres')
  await expect(page.getByRole('heading', { level: 1, name: 'Жанры' })).toBeVisible()
  await page.reload()
  await expect(page.getByRole('heading', { level: 1, name: 'Жанры' })).toBeVisible()
})

test('на разделах и на книге без обложки нет битых картинок', async ({ page }) => {
  const uid = await bookByTitle(page, 'Марс')
  for (const path of [
    '/',
    '/catalog',
    `/book/${uid}`,
    '/authors',
    '/series',
    '/genres',
    `/search?searchtype=m&searchterms=${encodeURIComponent('Марс')}`,
  ]) {
    await page.goto(path)
    await expectNoBrokenImages(page)
  }
})
