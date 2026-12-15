<script>
  import { api } from '../../api.js'
  import SettingsGroup from './SettingsGroup.svelte'

  let items = $state([])
  let error = $state('')
  let result = $state('')
  let checking = $state(false)

  async function load() {
    try {
      const d = await api.adminSettings()
      items = d.items.filter((it) => it.key === 'GOSOPDS_PROXY')
      error = ''
    } catch (e) {
      error = e.message
    }
  }

  $effect(() => {
    load()
  })

  async function test() {
    checking = true
    result = ''
    try {
      const d = await api.adminTelegramTest()
      const verdict = d.message || (d.ok ? 'Соединение работает' : 'Соединение не работает')
      result = d.ok || !d.error ? verdict : `${verdict}: ${d.error}`
    } catch (e) {
      result = `Ошибка: ${e.message}`
    } finally {
      checking = false
    }
  }
</script>

{#if error}
  <div class="card">Ошибка: {error}</div>
{:else if !items.length}
  <div class="card">Загрузка...</div>
{:else}
  <div class="card">
    <h2>Прокси</h2>
    <SettingsGroup {items} onChanged={load} />
    <p>
      <button disabled={checking} onclick={test}>Проверить соединение с Telegram</button>
      {#if result}
        <span class="muted"> {result}</span>
      {/if}
    </p>
  </div>
{/if}

<style>
  h2 { margin-top: 0; }
</style>