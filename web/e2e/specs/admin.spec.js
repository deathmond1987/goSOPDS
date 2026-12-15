import { test, expect } from '@playwright/test'
import { login, logout } from './helpers.js'

test('не-админ не видит «Админку» и получает отказ на /admin', async ({ page }) => {
  await login(page)
  const nav = page.getByRole('navigation')
  await expect(nav.getByRole('link', { name: 'Админка' })).toBeVisible()

  const created = await page.request.post('/api/admin/users', {
    data: { username: 'e2e_reader', password: 'secret1234', is_admin: false },
  })
  expect(created.ok()).toBe(true)

  await logout(page)
  await login(page, 'e2e_reader', 'secret1234')
  await expect(nav.getByRole('link', { name: 'Полка' })).toBeVisible()
  await expect(nav.getByRole('link', { name: 'Админка' })).toHaveCount(0)

  await page.goto('/admin')
  await expect(page.locator('main')).toContainText('Раздел доступен только администратору')
  await expect(page.getByRole('button', { name: 'Настройки', exact: true })).toHaveCount(0)

  await logout(page)
  await login(page)
  const removed = await page.request.delete('/api/admin/users/e2e_reader')
  expect(removed.ok()).toBe(true)
})

test('карточка «Состояние» в торренте скрывает технику и показывает скорость', async ({ page }) => {
  await login(page)
  await page.goto('/admin?tab=torrent')
  const card = page.locator('.card').filter({ has: page.getByRole('heading', { name: 'Состояние', exact: true }) })
  await expect(card).toBeVisible()
  for (const label of ['Раздача', 'Info hash', 'Staging']) {
    await expect(card.getByText(label, { exact: true })).toHaveCount(0)
  }
  await expect(card.locator('code')).toHaveCount(0)
  await expect(card.getByText('Скорость', { exact: true })).toBeVisible()
  await expect(card.getByText('Прогресс', { exact: true })).toBeVisible()
  await expect(card.getByText('Пиров', { exact: true })).toBeVisible()
})

test('вкладки админки переключаются', async ({ page }) => {
  await login(page)
  await page.goto('/admin')
  await expect(page.getByRole('heading', { level: 1, name: 'Админка' })).toBeVisible()
  for (const tab of ['Настройки', 'Книги', 'Каталог', 'Пользователи', 'Torrent', 'Телеграм-бот', 'Прокси']) {
    await expect(page.getByRole('button', { name: tab, exact: true })).toBeVisible()
  }
  await page.getByRole('button', { name: 'Книги', exact: true }).click()
  await expect(page).toHaveURL(/tab=books/)
  await expect(page.getByRole('button', { name: 'Книги', exact: true })).toHaveClass(/current/)
  await page.getByRole('button', { name: 'Каталог', exact: true }).click()
  await expect(page).toHaveURL(/tab=catalog/)
  await page.getByRole('button', { name: 'Torrent', exact: true }).click()
  await expect(page).toHaveURL(/tab=torrent/)
  await expect(page.getByRole('heading', { name: 'Состояние' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Настройки torrent' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Слежение за booktracker' })).toBeVisible()
  await page.getByRole('button', { name: 'Телеграм-бот', exact: true }).click()
  await expect(page).toHaveURL(/tab=telebot/)
  await page.getByRole('button', { name: 'Прокси', exact: true }).click()
  await expect(page).toHaveURL(/tab=proxy/)
  await page.getByRole('button', { name: 'Пользователи', exact: true }).click()
  await expect(page).toHaveURL(/tab=users/)
  await page.getByRole('button', { name: 'Настройки', exact: true }).click()
  await expect(page).toHaveURL(/tab=settings/)
})

test('настройки бота и torrent вынесены на отдельные вкладки', async ({ page }) => {
  await login(page)
  await page.goto('/admin?tab=settings')
  await expect(page.locator('table.grid').getByText('GOSOPDS_TELEBOT_ENABLE')).toHaveCount(0)
  await expect(page.locator('table.grid').getByText('GOSOPDS_TORRENT_ENABLED')).toHaveCount(0)
  await expect(page.locator('table.grid').getByText('GOSOPDS_PROXY')).toHaveCount(0)
  await expect(page.getByText('вынесены на отдельные вкладки')).toBeVisible()

  await page.goto('/admin?tab=telebot')
  await expect(page.getByRole('heading', { name: 'Настройки Telegram-бота' })).toBeVisible()
  await expect(page.locator('table.grid tbody tr').filter({ hasText: 'GOSOPDS_TELEBOT_ENABLE' })).toBeVisible()
  await expect(page.locator('table.grid tbody tr').filter({ hasText: 'GOSOPDS_TELEBOT_PROXY' })).toHaveCount(0)

  await page.goto('/admin?tab=proxy')
  await expect(page.getByRole('heading', { name: 'Прокси' })).toBeVisible()
  await expect(page.locator('table.grid tbody tr').filter({ hasText: 'GOSOPDS_PROXY' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Проверить соединение с Telegram', exact: true })).toBeVisible()
})

test('настройка сохраняется, применяется и сбрасывается', async ({ page }) => {
  await login(page)
  await page.goto('/admin?tab=settings')
  const row = page.locator('table.grid tbody tr').filter({ hasText: 'GOSOPDS_TITLE' }).first()
  await expect(row).toBeVisible()
  await row.locator('input[type="text"]').fill('UI E2E Title')
  await row.getByRole('button', { name: 'Сохранить' }).click()
  await expect(page.getByText('Сохранено: GOSOPDS_TITLE')).toBeVisible()

  await page.goto('/')
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('UI E2E Title')

  await page.goto('/admin?tab=settings')
  const row2 = page.locator('table.grid tbody tr').filter({ hasText: 'GOSOPDS_TITLE' }).first()
  await row2.getByRole('button', { name: 'Сброс' }).click()
  await expect(page.getByText('Сброшен default: GOSOPDS_TITLE')).toBeVisible()
  await page.goto('/')
  await expect(page.getByRole('heading', { level: 1 })).not.toHaveText('UI E2E Title')
})

test('иконка сайта не настраивается из админки', async ({ page }) => {
  await login(page)
  await page.goto('/admin?tab=settings')
  await expect(page.locator('table.grid').getByText('GOSOPDS_ICON')).toHaveCount(0)
})

test('cron-расписание планового скана скрыт при выключенном GOSOPDS_SCAN_SCHEDULED', async ({ page }) => {
  await login(page)
  await page.goto('/admin?tab=settings')
  const sched = page.locator('table.grid tbody tr').filter({ hasText: 'GOSOPDS_SCAN_SCHEDULED' })
  const shed = page.locator('table.grid tbody tr').filter({ hasText: 'GOSOPDS_SCAN_SHED_HOUR' })
  await expect(sched).toBeVisible()
  await expect(shed).toHaveCount(0)

  await sched.locator('select').selectOption('true')
  await expect(shed).toBeVisible()
  await sched.getByRole('button', { name: 'Сохранить' }).click()
  await expect(page.getByText('Сохранено: GOSOPDS_SCAN_SCHEDULED')).toBeVisible()

  await page.reload()
  await expect(shed).toBeVisible()

  await sched.getByRole('button', { name: 'Сброс' }).click()
  await expect(shed).toHaveCount(0)
})

test('числовую настройку можно сохранить из UI', async ({ page }) => {
  await login(page)
  await page.goto('/admin?tab=settings')
  const row = page.locator('table.grid tbody tr').filter({ hasText: 'GOSOPDS_COVER_THUMB_SIZE' })
  await expect(row).toBeVisible()
  await row.locator('input[type="number"]').fill('401')
  await row.getByRole('button', { name: 'Сохранить' }).click()
  await expect(page.getByText('Сохранено: GOSOPDS_COVER_THUMB_SIZE')).toBeVisible()
  await page.reload()
  const row2 = page.locator('table.grid tbody tr').filter({ hasText: 'GOSOPDS_COVER_THUMB_SIZE' }).first()
  await expect(row2.locator('input[type="number"]')).toHaveValue('401')
  await row2.getByRole('button', { name: 'Сброс' }).click()
  await expect(page.getByText('Сброшен default: GOSOPDS_COVER_THUMB_SIZE')).toBeVisible()
})

test('некорректное значение настройки показывает ошибку', async ({ page }) => {
  await login(page)
  await page.goto('/admin?tab=settings')
  const row = page.locator('table.grid tbody tr').filter({ hasText: 'GOSOPDS_COVER_THUMB_SIZE' })
  await expect(row).toBeVisible()
  await row.locator('input[type="number"]').fill('')
  await row.getByRole('button', { name: 'Сохранить' }).click()
  await expect(page.getByText(/Ошибка:/)).toBeVisible()
})

test('поиск книг в админке: debounce — один запрос на серию нажатий', async ({ page }) => {
  await login(page)
  let reqs = 0
  page.on('request', (r) => {
    if (r.url().includes('/api/admin/books?')) reqs++
  })
  await page.goto('/admin?tab=books')
  await page.waitForTimeout(700)
  expect(reqs).toBe(1)
  const input = page.locator('form.search input[type="text"]')
  await input.pressSequentially('аа', { delay: 40 })
  await page.waitForTimeout(700)
  expect(reqs).toBe(2)
})

test('вкладка книги: список и правка с отменой', async ({ page }) => {
  await login(page)
  await page.goto('/admin?tab=books')
  const rows = page.locator('table.grid tbody tr')
  await expect(rows.first()).toBeVisible()
  expect(await rows.count()).toBeGreaterThan(0)
  await rows.first().getByRole('button', { name: 'Правка' }).click()
  const dlg = page.locator('dialog.editdialog')
  await expect(dlg).toBeVisible()
  await expect(dlg).toContainText('Правка книги #')
  await dlg.getByRole('button', { name: 'Отмена' }).click()
  await expect(dlg).toBeHidden()
})

test('кнопка «Удалить» во всех вкладках админки оформлена одинаково', async ({ page }) => {
  await login(page)
  const styles = []
  for (const tab of ['books', 'catalog', 'users']) {
    await page.goto(`/admin?tab=${tab}`)
    const btn = page.locator('table.grid tbody tr').first().getByRole('button', { name: 'Удалить' })
    await expect(btn).toBeVisible()
    styles.push(
      await btn.evaluate((el) => {
        const cs = getComputedStyle(el)
        return [cs.backgroundColor, cs.color, cs.borderColor, cs.padding, cs.fontSize, cs.borderRadius].join('|')
      })
    )
  }
  expect(styles[1], 'catalog vs books').toBe(styles[0])
  expect(styles[2], 'users vs books').toBe(styles[0])
})

test('вкладка каталог: создание и удаление узла', async ({ page }) => {
  page.on('dialog', (d) => d.accept())
  await login(page)
  await page.goto('/admin?tab=catalog')
  await page.locator('input[placeholder="например Lib или ."]').fill('.')
  await page.locator('.card input[type="text"]').nth(1).fill('E2ENode')
  await page.getByRole('button', { name: 'Создать', exact: true }).first().click()
  await expect(page.getByText('Создан узел: E2ENode')).toBeVisible()
  const row = page.locator('table.grid tbody tr').filter({ hasText: 'E2ENode' })
  await expect(row).toBeVisible()
  await row.getByRole('button', { name: 'Удалить' }).click()
  await expect(page.getByText('Удалён:')).toBeVisible()
  await expect(row).toHaveCount(0)
})

test('вкладка пользователи: создание и удаление', async ({ page }) => {
  page.on('dialog', (d) => d.accept())
  await login(page)
  await page.goto('/admin?tab=users')
  await expect(page.locator('table.grid tbody tr').filter({ hasText: 'admin' })).toBeVisible()
  await page.locator('input[size="20"]').first().fill('e2etest')
  await page.locator('input[type="password"]').first().fill('secret1234')
  await page.getByRole('button', { name: 'Создать', exact: true }).click()
  await expect(page.getByText('Создан пользователь: e2etest')).toBeVisible()
  const row = page.locator('table.grid tbody tr').filter({ hasText: 'e2etest' })
  await expect(row).toBeVisible()
  await row.getByRole('button', { name: 'Удалить' }).click()
  await expect(row).toHaveCount(0)
})

test('правка книги: модал открывается без прокрутки на низком окне и закрывается сохранением', async ({ page }) => {
  await login(page)
  await page.setViewportSize({ width: 1280, height: 420 })
  await page.goto('/admin?tab=books')
  const rows = page.locator('table.grid tbody tr')
  await expect(rows.first()).toBeVisible()
  const last = rows.last()
  await last.scrollIntoViewIfNeeded()
  await last.getByRole('button', { name: 'Правка' }).click()
  const dlg = page.locator('dialog.editdialog')
  await expect(dlg).toBeVisible()
  const box = await dlg.boundingBox()
  expect(box).not.toBeNull()
  expect(box.y).toBeGreaterThanOrEqual(0)
  expect(box.y + box.height).toBeLessThanOrEqual(420)
  const title = dlg.locator('input.title')
  const original = await title.inputValue()
  let renamed = false
  try {
    await title.fill('Модалка-правка')
    await dlg.getByRole('button', { name: 'Сохранить' }).click()
    await expect(dlg).toBeHidden()
    await expect(page.locator('table.grid')).toContainText('Модалка-правка')
    renamed = true
  } finally {
    // Заголовок книги читают другие спеки (поиск «Марс», facets «МАР»,
    // обложка книги без Cover), поэтому возвращаем исходное значение —
    // иначе этот тест ломает все последующие.
    if (renamed) {
      const row = page.locator('table.grid tbody tr').filter({ hasText: 'Модалка-правка' })
      await row.getByRole('button', { name: 'Правка' }).click()
      await expect(dlg).toBeVisible()
      await dlg.locator('input.title').fill(original)
      await dlg.getByRole('button', { name: 'Сохранить' }).click()
      await expect(dlg).toBeHidden()
    }
  }
})

test('правка книги: Esc и клик по фону закрывают окно без сохранения', async ({ page }) => {
  await login(page)
  await page.goto('/admin?tab=books')
  const rows = page.locator('table.grid tbody tr')
  await expect(rows.first()).toBeVisible()
  await rows.first().getByRole('button', { name: 'Правка' }).click()
  const dlg = page.locator('dialog.editdialog')
  await expect(dlg).toBeVisible()
  await dlg.locator('input[type="text"]').first().fill('Не сохранённый заголовок')
  await page.keyboard.press('Escape')
  await expect(dlg).toBeHidden()
  await rows.first().getByRole('button', { name: 'Правка' }).click()
  await expect(dlg).toBeVisible()
  await expect(dlg.locator('input[type="text"]').first()).not.toHaveValue('Не сохранённый заголовок')
  await page.mouse.click(10, 10)
  await expect(dlg).toBeHidden()
})

test('кнопки «Правка» и «Удалить» в строке книги одинакового размера', async ({ page }) => {
  await login(page)
  await page.goto('/admin?tab=books')
  const row = page.locator('table.grid tbody tr').first()
  const editBtn = row.getByRole('button', { name: 'Правка' })
  const delBtn = row.getByRole('button', { name: 'Удалить' })
  await expect(editBtn).toBeVisible()
  await expect(delBtn).toBeVisible()
  const a = await editBtn.boundingBox()
  const b = await delBtn.boundingBox()
  expect(a).not.toBeNull()
  expect(b).not.toBeNull()
  expect(Math.abs(a.width - b.width)).toBeLessThanOrEqual(1)
  expect(Math.abs(a.height - b.height)).toBeLessThanOrEqual(1)
})

test('вкладки «Настройки», «Телеграм-бот» и «Прокси» оформлены одинаково: карточка с заголовком', async ({ page }) => {
  await login(page)
  for (const [tab, heading] of [
    ['settings', 'Общие настройки'],
    ['telebot', 'Настройки Telegram-бота'],
    ['proxy', 'Прокси'],
  ]) {
    await page.goto(`/admin?tab=${tab}`)
    const card = page
      .locator('main .card')
      .filter({ has: page.getByRole('heading', { level: 2, name: heading }) })
    await expect(card, tab).toHaveCount(1)
    await expect(card.locator('table.grid'), tab).toHaveCount(1)
  }
})

test('секретная настройка: после сохранения показана маска «задан»', async ({ page }) => {
  await login(page)
  await page.goto('/admin?tab=telebot')
  const row = page.locator('table.grid tbody tr').filter({ hasText: 'GOSOPDS_TELEBOT_API_TOKEN' })
  const input = row.locator('input')
  await expect(row.locator('.secretset')).toHaveCount(0)

  await input.fill('7012345678:AAHfakeTOKENforUItest')
  await row.getByRole('button', { name: 'Сохранить' }).click()
  await expect(page.getByText('Сохранено: GOSOPDS_TELEBOT_API_TOKEN')).toBeVisible()

  await expect(input).toHaveValue('')
  const mask = row.locator('.secretset')
  await expect(mask).toBeVisible()
  await expect(mask).toContainText('••••••••')
  await expect(mask).toContainText('задан')
  await expect(input).toHaveAttribute('placeholder', 'введите новый, чтобы заменить')

  await row.getByRole('button', { name: 'Сброс' }).click()
  await expect(page.getByText('Сброшен default: GOSOPDS_TELEBOT_API_TOKEN')).toBeVisible()
  await expect(row.locator('.secretset')).toHaveCount(0)
  await expect(input).toHaveAttribute('placeholder', 'не задан')
})

test('прокси: значение отображается открыто (не секрет)', async ({ page }) => {
  await login(page)
  await page.goto('/admin?tab=proxy')
  const row = page.locator('table.grid tbody tr').filter({ hasText: 'GOSOPDS_PROXY' })
  const input = row.locator('input')
  await expect(input).toHaveAttribute('type', 'text')
  await input.fill('socks5://127.0.0.1:1080')
  await row.getByRole('button', { name: 'Сохранить' }).click()
  await expect(page.getByText('Сохранено: GOSOPDS_PROXY')).toBeVisible()
  await expect(input).toHaveValue('socks5://127.0.0.1:1080')
  await row.getByRole('button', { name: 'Сброс' }).click()
  await expect(page.getByText('Сброшен default: GOSOPDS_PROXY')).toBeVisible()
})

test('настройки: таблица не вызывает горизонтальное переполнение на узком окне', async ({ page }) => {
  await login(page)
  await page.setViewportSize({ width: 900, height: 900 })
  await page.goto('/admin?tab=telebot')
  await page.locator('table.grid').waitFor()
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)
  expect(overflow).toBeLessThanOrEqual(0)
})

test('настройки импорта и наблюдения применяются на лету, без перезапуска', async ({ page }) => {
  await login(page)
  await page.goto('/admin?tab=settings')
  await page.locator('table.grid').waitFor()
  const keys = [
    'GOSOPDS_BOOK_EXTENSIONS',
    'GOSOPDS_INPX_ENABLE',
    'GOSOPDS_INPX_SKIP_UNCHANGED',
    'GOSOPDS_INPX_TEST_ZIP',
    'GOSOPDS_INPX_TEST_FILES',
    'GOSOPDS_SCAN_WATCH',
    'GOSOPDS_SCAN_WATCH_INTERVAL',
  ]
  for (const key of keys) {
    const row = page.locator('table.grid tbody tr').filter({ hasText: new RegExp('\\b' + key + '\\b') })
    await expect(row).toHaveCount(1)
    await expect(row.locator('.badge', { hasText: 'на лету' })).toBeVisible()
    await expect(row.locator('.badge', { hasText: 'restart' })).toHaveCount(0)
  }
  await expect(page.locator('table.grid tbody tr').filter({ hasText: /\bGOSOPDS_ROOT_LIB\b/ })).toHaveCount(0)
  const res = await page.request.put('/api/admin/settings', { data: { key: 'GOSOPDS_ROOT_LIB', value: '/x' } })
  expect(res.status()).toBe(400)
})
