<script>
  import { api } from '../../api.js'
  import SettingsGroup from './SettingsGroup.svelte'

  let items = $state([])
  let error = $state('')

  async function load() {
    try {
      const d = await api.adminSettings()
      items = d.items.filter((it) => it.key.startsWith('GOSOPDS_TELEBOT_'))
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
    <h2>Настройки Telegram-бота</h2>
    <SettingsGroup {items} onChanged={load} />
  </div>
{/if}

<style>
  h2 { margin-top: 0; }
</style>