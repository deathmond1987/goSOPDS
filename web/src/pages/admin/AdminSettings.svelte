<script>
  import { api } from '../../api.js'
  import SettingsGroup from './SettingsGroup.svelte'

  let items = $state([])
  let error = $state('')

  function hidden(key) {
    return (
      key === 'GOSOPDS_PROXY' ||
      key.startsWith('GOSOPDS_TORRENT_') ||
      key.startsWith('GOSOPDS_TELEBOT_') ||
      key.startsWith('GOSOPDS_BOOKTRACKER_')
    )
  }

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
    <SettingsGroup {items} onChanged={load} />
  </div>
{/if}

<style>
  h2 { margin-top: 0; }
</style>