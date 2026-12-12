<script>
  import { api } from '../../api.js'

  let items = $state([])
  let error = $state('')
  let msg = $state('')
  let busy = $state(false)
  let parent = $state('')
  let name = $state('')
  let catType = $state(0)

  async function load() {
    try {
      const d = await api.adminCatalog()
      items = d.items
      error = ''
    } catch (e) {
      error = e.message
    }
  }

  $effect(() => {
    load()
  })

  async function create() {
    busy = true
    msg = ''
    try {
      await api.adminCreateCatalog({ parent, name, cat_type: Number(catType) })
      msg = `Создан узел: ${name}`
      name = ''
      await load()
    } catch (e) {
      msg = `Ошибка: ${e.message}`
    } finally {
      busy = false
    }
  }

  async function del(it) {
    if (!confirm(`Удалить узел каталога «${it.path}»?`)) return
    busy = true
    msg = ''
    try {
      await api.adminDeleteCatalog(it.path)
      msg = `Удалён: ${it.path}`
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
{:else if !items.length}
  <div class="card">Загрузка...</div>
{:else}
  {#if msg}
    <p class="muted">{msg}</p>
  {/if}
  <div class="card">
    <h3>Создать узел</h3>
    <label>Родитель
      <input type="text" size="30" bind:value={parent} placeholder="например Lib или ." disabled={busy} />
    </label>
    <label>Имя
      <input type="text" size="30" bind:value={name} disabled={busy} />
    </label>
    <label>Тип
      <select bind:value={catType} disabled={busy}>
        <option value={0}>0 — обычная</option>
        <option value={1}>1 — ZIP</option>
        <option value={2}>2 — INPX</option>
      </select>
    </label>
    <button onclick={create} disabled={busy || !name.trim()}>Создать</button>
  </div>
  <table class="grid">
    <thead>
      <tr>
        <th>Путь</th>
        <th>Родитель</th>
        <th>Тип</th>
        <th>Размер</th>
        <th>Книг</th>
        <th></th>
      </tr>
    </thead>
    <tbody>
      {#each items as it (it.path)}
        <tr>
          <td>{it.path}</td>
          <td class="muted small">{it.parent}</td>
          <td class="muted small">{it.cat_type}</td>
          <td class="muted small">{it.size}</td>
          <td>{it.books}</td>
          <td>
            <button onclick={() => del(it)} disabled={busy} class="danger">Удалить</button>
          </td>
        </tr>
      {/each}
    </tbody>
  </table>
{/if}

<style>
  .card label { display: block; margin: 0.4rem 0; }
  button.danger { background: #a33; color: #fff; border-color: #a33; }
  .small { font-size: 0.8rem; }
</style>
