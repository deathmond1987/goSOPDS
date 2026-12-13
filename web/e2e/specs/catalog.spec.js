import { test, expect } from '@playwright/test'
import { login } from './helpers.js'

async function makeNode(page, parent, name) {
  const r = await page.request.post('/api/admin/catalog', { data: { parent, name } })
  expect(r.ok(), `create ${name}: ${await r.text()}`).toBe(true)
}

async function dropNode(page, path) {
  const r = await page.request.delete(`/api/admin/catalog?path=${encodeURIComponent(path)}`)
  expect(r.ok(), `delete ${path}: ${await r.text()}`).toBe(true)
}

test('цепочка пустых узлов каталога проваливается до последнего', async ({ page }) => {
  await login(page)
  await makeNode(page, '.', 'e2eA')
  await makeNode(page, 'e2eA', 'e2eB')
  await makeNode(page, 'e2eA/e2eB', 'e2eC')
  try {
    await page.goto('/catalog?cat=e2eA')
    await expect(page.locator('.crumbs a').last()).toHaveText('e2eC')
    await expect(page.locator('.crumbs a').filter({ hasText: 'e2eA' })).toHaveCount(1)
    await expect(page.locator('.crumbs a').filter({ hasText: 'e2eB' })).toHaveCount(1)
    await expect(page.getByText('Пусто')).toBeVisible()
  } finally {
    await dropNode(page, 'e2eA/e2eB/e2eC')
    await dropNode(page, 'e2eA/e2eB')
    await dropNode(page, 'e2eA')
  }
})

test('узел каталога с несколькими детьми не проваливается', async ({ page }) => {
  await login(page)
  await makeNode(page, '.', 'e2eMulti')
  await makeNode(page, 'e2eMulti', 'e2eM1')
  await makeNode(page, 'e2eMulti', 'e2eM2')
  try {
    await page.goto('/catalog?cat=e2eMulti')
    await expect(page.locator('.crumbs a').last()).toHaveText('e2eMulti')
    await expect(page.locator('main a', { hasText: 'e2eM1' })).toBeVisible()
    await expect(page.locator('main a', { hasText: 'e2eM2' })).toBeVisible()
  } finally {
    await dropNode(page, 'e2eMulti/e2eM1')
    await dropNode(page, 'e2eMulti/e2eM2')
    await dropNode(page, 'e2eMulti')
  }
})
