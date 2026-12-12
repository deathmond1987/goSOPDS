<script>
  import { api } from '../../api.js'

  let status = $state(null)
  let items = $state([])
  let values = $state({})
  let error = $state('')
  let msg = $state('')
  let busy = $state(false)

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
    try {
      const d = await api.adminTorrentStatus()
      status = d
      const s = await api.adminSettings()
      items = s.items.filter((it) => it.key.startsWith('GOSOPDS_TORRENT_'))
      const v = {}
      for (const it of items) v[it.key] = it.value
      values = v
      error = ''
    } catch (e) {
      error = e.message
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
      await load()
    } catch (e) {
      msg = `Ошибка: ${e.message}`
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
</script>

{#if error}
  <div class="card">Ошибка: {error}</div>
{:else if !status}
  <div class="card">Загрузка...</div>
{:else}
  {#if msg}
    <p class="muted">{msg}</p>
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
            <td>{it.desc}</td>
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
{/if}

<style>
  .bar { background: #333; height: 8px; border-radius: 4px; margin-top: 4px; }
  .fill { background: var(--accent); height: 8px; border-radius: 4px; }
  .err { color: #e66; }
  h2 { margin-top: 0; }
</style>