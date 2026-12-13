<script>
  import { api } from '../../api.js'

  let status = $state(null)
  let items = $state([])
  let values = $state({})
  let btStatus = $state(null)
  let btItems = $state([])
  let btValues = $state({})
  let error = $state('')
  let pollError = $state('')
  let loadToken = 0
  let msg = $state('')
  let busy = $state(false)
  let toast = $state('')
  let savedKeys = $state({})
  let toastTimer = null

  function notify(text) {
    toast = text
    if (toastTimer) clearTimeout(toastTimer)
    toastTimer = setTimeout(() => { toast = '' }, 4000)
  }

  function markSaved(key) {
    savedKeys = { ...savedKeys, [key]: true }
    setTimeout(() => {
      const next = { ...savedKeys }
      delete next[key]
      savedKeys = next
    }, 4000)
  }

  const activityLabels = {
    idle: 'ожидание',
    verifying: 'проверяет библиотеку: сверяет хэши файлов с раздачей',
    fetching: 'скачивает изменённые файлы с пиров',
    placing: 'размещает изменённые файлы в библиотеке',
    done: 'синхронизировано',
    stopped: 'остановлено пользователем',
    error: 'ошибка',
  }

  const progressLabel = $derived(
    status?.state.status === 'verifying'
      ? 'проверено'
      : status?.state.status === 'fetching'
        ? 'скачано'
        : '',
  )

  async function load() {
    const t = ++loadToken
    try {
      const [d, s, bt] = await Promise.all([
        api.adminTorrentStatus(),
        api.adminSettings(),
        api.adminBooktrackerStatus(),
      ])
      if (t !== loadToken) return
      status = d
      btStatus = bt
      items = s.items.filter((it) => it.key.startsWith('GOSOPDS_TORRENT_'))
      const v = {}
      for (const it of items) v[it.key] = it.value
      values = v
      btItems = s.items.filter((it) => it.key.startsWith('GOSOPDS_BOOKTRACKER_'))
      const bv = {}
      for (const it of btItems) bv[it.key] = it.value
      btValues = bv
      error = ''
      pollError = ''
    } catch (e) {
      if (t !== loadToken) return
      if (status) pollError = e.message
      else error = e.message
    }
  }

  $effect(() => {
    load()
    const iv = setInterval(load, 5000)
    return () => clearInterval(iv)
  })

  let pct = $derived(
    status && status.state.total > 0
      ? Math.min(100, Math.round((status.state.downloaded / status.state.total) * 100))
      : 0,
  )

  function fmtBytes(n) {
    if (!n) return '0 Б'
    const units = ['Б', 'КБ', 'МБ', 'ГБ', 'ТБ']
    let i = 0
    let x = n
    while (x >= 1024 && i < units.length - 1) {
      x /= 1024
      i++
    }
    return `${x.toFixed(i ? 1 : 0)} ${units[i]}`
  }

  async function save(key, value) {
    busy = true
    msg = ''
    try {
      await api.adminSaveSetting(key, value)
      msg = `Сохранено: ${key}`
      markSaved(key)
      notify(`✓ ${key} сохранено`)
      await load()
    } catch (e) {
      msg = `Ошибка: ${e.message}`
      notify(`✗ ${key}: ${e.message}`)
    } finally {
      busy = false
    }
  }

  async function reset(key) {
    busy = true
    msg = ''
    try {
      await api.adminResetSetting(key)
      msg = `Сброшен default: ${key}`
      await load()
    } catch (e) {
      msg = `Ошибка: ${e.message}`
    } finally {
      busy = false
    }
  }

  async function sync() {
    busy = true
    msg = ''
    try {
      const d = await api.adminTorrentSync()
      msg = d.started ? 'Синхронизация запущена' : ''
      await load()
    } catch (e) {
      msg = `Ошибка: ${e.message}`
    } finally {
      busy = false
    }
  }

  async function stop() {
    busy = true
    msg = ''
    try {
      const d = await api.adminTorrentStop()
      msg = d.stopped ? 'Синхронизация остановлена' : 'Активная синхронизация не найдена'
      await load()
    } catch (e) {
      msg = `Ошибка: ${e.message}`
    } finally {
      busy = false
    }
  }

  async function checkBooktracker() {
    busy = true
    msg = ''
    try {
      const d = await api.adminBooktrackerCheck()
      msg = d.ok ? 'Проверка темы выполнена' : `Ошибка проверки: ${d.status?.last_error || 'неизвестно'}`
      await load()
    } catch (e) {
      msg = `Ошибка: ${e.message}`
    } finally {
      busy = false
    }
  }

  async function applyBooktracker() {
    busy = true
    msg = ''
    try {
      const d = await api.adminBooktrackerApply()
      msg = d.ok ? 'Обновление применено, начата дельта-докачка' : `Ошибка: ${d.error || 'неизвестно'}`
      await load()
    } catch (e) {
      msg = `Ошибка: ${e.message}`
    } finally {
      busy = false
    }
  }

  function humanSize(n) {
    if (n == null) return '—'
    const units = ['Б', 'КБ', 'МБ', 'ГБ', 'ТБ', 'ПБ']
    let v = n
    let i = 0
    while (v >= 1000 && i < units.length - 1) {
      v /= 1000
      i++
    }
    return (i === 0 ? v : v.toFixed(1)) + ' ' + units[i]
  }

</script>

{#if error}
  <div class="card">Ошибка: {error}</div>
{:else if !status}
  <div class="card">Загрузка...</div>
{:else}
  {#if msg}
    <p class="muted">{msg}</p>
  {/if}

  {#if pollError}
    <p class="err">Опрос обновился с ошибкой: {pollError}</p>
  {/if}

  {#if toast}
    <div class="toast">{toast}</div>
  {/if}

  <div class="card">
    <h2>Состояние</h2>
    <table class="grid">
      <tbody>
        <tr>
          <td>Статус</td>
          <td>{activityLabels[status.state.status] || status.state.status || '—'}</td>
        </tr>
        <tr>
          <td>Раздача</td>
          <td>{status.state.name || '—'}</td>
        </tr>
        <tr>
          <td>Info hash</td>
          <td><code>{status.state.infohash || '—'}</code></td>
        </tr>
        <tr>
          <td>Прогресс</td>
          <td>
            {progressLabel ? progressLabel + ' ' : ''}{fmtBytes(status.state.downloaded)} / {fmtBytes(status.state.total)} ({pct}%)
            <div class="bar"><div class="fill" style="width: {pct}%"></div></div>
          </td>
        </tr>
        <tr>
          <td>Пиров</td>
          <td>{status.state.peers}</td>
        </tr>
        <tr>
          <td>Последняя синхронизация</td>
          <td>{status.state.last_sync || '—'}</td>
        </tr>
        {#if status.state.error}
          <tr>
            <td>Ошибка</td>
            <td class="err">{status.state.error}</td>
          </tr>
        {/if}
        <tr>
          <td>Staging</td>
          <td><code>{status.staging_dir}</code></td>
        </tr>
      </tbody>
    </table>
    <p>
      {#if status.state.status === 'stopped'}
        <button disabled={busy} onclick={sync}>Продолжить</button>
      {:else}
        <button disabled={busy} onclick={sync}>Синхронизировать сейчас</button>
      {/if}
      <button disabled={busy} onclick={stop}>Остановить</button>
    </p>
  </div>

  <div class="card">
    <h2>Настройки torrent</h2>
    <table class="grid">
      <thead>
        <tr>
          <th>Параметр</th>
          <th>Значение</th>
          <th></th>
        </tr>
      </thead>
      <tbody>
        {#each items as it (it.key)}
          <tr>
            <td>
              {it.desc}
              {#if savedKeys[it.key]}<span class="saved-badge">✓ сохранено</span>{/if}
            </td>
            <td>
              {#if it.type === 'bool'}
                <input
                  type="checkbox"
                  checked={values[it.key] === 'true'}
                  onchange={(e) => save(it.key, e.target.checked ? 'true' : 'false')}
                />
              {:else if it.secret}
                <input
                  type="password"
                  placeholder="не задан"
                  value=""
                  onblur={(e) => {
                    if (e.target.value) save(it.key, e.target.value)
                  }}
                />
              {:else}
                <input
                  type="text"
                  value={values[it.key] || ''}
                  onblur={(e) => {
                    if (e.target.value !== (values[it.key] || '')) save(it.key, e.target.value)
                  }}
                />
              {/if}
            </td>
            <td>
              <button disabled={busy} onclick={() => reset(it.key)}>Сброс</button>
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>

  <div class="card">
    <h2>Слежение за booktracker</h2>
    {#if btStatus}
      <table class="grid">
        <tbody>
          <tr>
            <td>Опрос включён</td>
            <td>{btStatus.enabled ? 'да' : 'нет'}</td>
          </tr>
          <tr>
            <td>Тема</td>
            <td>
              {btStatus.url || '—'}
              {#if btStatus.topic_id}
                <span class="muted">(t={btStatus.topic_id})</span>
              {/if}
            </td>
          </tr>
          <tr>
            <td>Интервал проверки</td>
            <td>{btStatus.interval_seconds} c</td>
          </tr>
          <tr>
            <td>Режим применения</td>
            <td>
              {btStatus.apply_mode === 'true'
                ? 'авто (дельта-докачка после sanity-гейта)'
                : btStatus.apply_mode === 'confirm'
                  ? 'подтверждение (уведомление + кнопка «Применить»)'
                  : 'выключено (только уведомление)'}
            </td>
          </tr>
          <tr>
            <td>Последняя проверка</td>
            <td>{btStatus.last_check || '—'}</td>
          </tr>
          {#if btStatus.last_error}
            <tr>
              <td>Ошибка</td>
              <td class="err">{btStatus.last_error}</td>
            </tr>
          {/if}
          <tr>
            <td>Текущий info hash</td>
            <td><code>{btStatus.current_hash || '—'}</code></td>
          </tr>
          <tr>
            <td>Обнаружено / применено</td>
            <td>
              <code>{btStatus.detected_hash || '—'}</code> / <code>{btStatus.applied_hash || '—'}</code>
            </td>
          </tr>
          <tr>
            <td>Последнее применение</td>
            <td>{btStatus.applied_at || '—'}</td>
          </tr>
        </tbody>
      </table>
      {#if btStatus.pending}
        <h3>Обновление, ожидающее подтверждения</h3>
        <table class="grid">
          <tbody>
            <tr>
              <td>Имя</td>
              <td>{btStatus.pending.name || '—'}</td>
            </tr>
            <tr>
              <td>Размер</td>
              <td>{humanSize(btStatus.pending.size)}</td>
            </tr>
            <tr>
              <td>Файлов</td>
              <td>{btStatus.pending.file_count || '—'}</td>
            </tr>
            <tr>
              <td>Infohash</td>
              <td><code>{btStatus.pending.hash}</code></td>
            </tr>
            <tr>
              <td>Обнаружено</td>
              <td>{btStatus.pending.detected_at || '—'}</td>
            </tr>
            <tr>
              <td>Sanity-гейт</td>
              <td class={btStatus.pending.gate_error ? 'err' : ''}>
                {btStatus.pending.gate_error || (btStatus.pending.preview_ok ? 'пройден' : 'метаданные недоступны')}
              </td>
            </tr>
          </tbody>
        </table>
        <p>
          <button disabled={busy} onclick={applyBooktracker}>Применить обновление</button>
        </p>
      {/if}
      <p>
        <button disabled={busy} onclick={checkBooktracker}>Проверить сейчас</button>
        <a href={btStatus.url || btStatus.default_url} target="_blank" rel="noopener">
          Открыть booktracker
        </a>
      </p>
    {/if}
    <table class="grid">
      <thead>
        <tr>
          <th>Параметр</th>
          <th>Значение</th>
          <th></th>
        </tr>
      </thead>
      <tbody>
        {#each btItems as it (it.key)}
          <tr>
            <td>
              {it.desc}
              {#if savedKeys[it.key]}<span class="saved-badge">✓ сохранено</span>{/if}
            </td>
            <td>
              {#if it.type === 'bool'}
                <input
                  type="checkbox"
                  checked={btValues[it.key] === 'true'}
                  onchange={(e) => save(it.key, e.target.checked ? 'true' : 'false')}
                />
              {:else if it.values && it.values.length}
                <select
                  value={btValues[it.key] || ''}
                  disabled={busy}
                  onchange={(e) => save(it.key, e.target.value)}
                >
                  {#each it.values as v (v)}
                    <option value={v}>{v}</option>
                  {/each}
                </select>
              {:else}
                <input
                  type="text"
                  value={btValues[it.key] || ''}
                  onblur={(e) => {
                    if (e.target.value !== (btValues[it.key] || '')) save(it.key, e.target.value)
                  }}
                />
              {/if}
            </td>
            <td>
              <button disabled={busy} onclick={() => reset(it.key)}>Сброс</button>
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
{/if}

<style>
  .bar { background: #333; height: 8px; border-radius: 4px; margin-top: 4px; }
  .fill { background: var(--accent); height: 8px; border-radius: 4px; }
  .err { color: #e66; }
  h2 { margin-top: 0; }
  .toast {
    position: fixed; bottom: 1.5rem; right: 1.5rem; z-index: 100;
    background: var(--accent, #2a7); color: #fff;
    padding: 0.6rem 1rem; border-radius: 6px;
    box-shadow: 0 2px 8px rgba(0,0,0,.4);
    animation: toast-in .2s ease-out;
  }
  .saved-badge {
    display: inline-block; margin-left: 0.5rem;
    color: #2a7; font-size: 0.8rem; font-weight: 600;
  }
  @keyframes toast-in {
    from { opacity: 0; transform: translateY(8px); }
    to { opacity: 1; transform: translateY(0); }
  }
</style>