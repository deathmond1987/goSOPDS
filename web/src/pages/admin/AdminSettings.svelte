<script>
  import { api } from '../../api.js'
  import SettingsGroup from './SettingsGroup.svelte'

  const SCHEDULE_KEYS = new Set([
    'GOSOPDS_SCAN_SHED_MIN',
    'GOSOPDS_SCAN_SHED_HOUR',
    'GOSOPDS_SCAN_SHED_DAY',
    'GOSOPDS_SCAN_SHED_DOW',
  ])

  let items = $state([])
  let error = $state('')

  function hidden(key) {
    return (
      key === 'GOSOPDS_PROXY' ||
      key === 'GOSOPDS_ICON' ||
      key.startsWith('GOSOPDS_TORRENT_') ||
      key.startsWith('GOSOPDS_TELEBOT_') ||
      key.startsWith('GOSOPDS_BOOKTRACKER_')
    )
  }

  let scheduled = $derived(
    items.some((it) => it.key === 'GOSOPDS_SCAN_SCHEDULED' && it.value === 'true'),
  )

  let shown = $derived(items.filter((it) => scheduled || !SCHEDULE_KEYS.has(it.key)))

  async function load() {
    try {
      const d = await api.adminSettings()
      items = d.items.filter((it) => !hidden(it.key))
      error = ''
    } catch (e) {
      error = e.message
    }
  }

  $effect(() => {
    load()
  })
</script>

{#if error}
  <div class="card">Ошибка: {error}</div>
{:else if !items.length}
  <div class="card">Загрузка...</div>
{:else}
  <div class="card">
    <h2>Общие настройки</h2>
    <p class="muted">Настройки Telegram-бота, torrent, прокси и слежения за booktracker вынесены на отдельные вкладки.</p>
    {#if !scheduled}
      <p class="muted">Cron-расписание планового скана скрыто: GOSOPDS_SCAN_SCHEDULED=false.</p>
    {/if}
    <SettingsGroup items={shown} onChanged={load} />
  </div>
{/if}

<style>
  h2 { margin-top: 0; }
</style>