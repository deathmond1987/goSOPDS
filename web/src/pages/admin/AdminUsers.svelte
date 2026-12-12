<script>
  import { api } from '../../api.js'

  let items = $state([])
  let error = $state('')
  let msg = $state('')
  let busy = $state(false)
  let newUser = $state({ username: '', password: '', is_admin: false })
  let pwChange = $state({ name: '', password: '' })

  async function load() {
    try {
      const d = await api.adminUsers()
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
      await api.adminCreateUser({
        username: newUser.username,
        password: newUser.password,
        is_admin: newUser.is_admin,
      })
      msg = `Создан пользователь: ${newUser.username}`
      newUser = { username: '', password: '', is_admin: false }
      await load()
    } catch (e) {
      msg = `Ошибка: ${e.message}`
    } finally {
      busy = false
    }
  }

  async function toggle(it, field) {
    busy = true
    msg = ''
    try {
      await api.adminSaveUser(it.username, { [field]: !it[field] })
      await load()
    } catch (e) {
      msg = `Ошибка: ${e.message}`
    } finally {
      busy = false
    }
  }

  async function changePw() {
    busy = true
    msg = ''
    try {
      await api.adminSaveUser(pwChange.name, { password: pwChange.password })
      msg = `Пароль изменён: ${pwChange.name}`
      pwChange = { name: '', password: '' }
    } catch (e) {
      msg = `Ошибка: ${e.message}`
    } finally {
      busy = false
    }
  }

  async function del(it) {
    if (!confirm(`Удалить пользователя «${it.username}»?`)) return
    busy = true
    msg = ''
    try {
      await api.adminDeleteUser(it.username)
      msg = `Удалён: ${it.username}`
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
    <h3>Новый пользователь</h3>
    <label>Логин
      <input type="text" size="20" bind:value={newUser.username} disabled={busy} />
    </label>
    <label>Пароль
      <input type="password" size="20" bind:value={newUser.password} disabled={busy} />
    </label>
    <label><input type="checkbox" bind:checked={newUser.is_admin} disabled={busy} /> администратор</label>
    <button onclick={create} disabled={busy || !newUser.username.trim() || newUser.password.length < 4}>Создать</button>
  </div>
  <div class="card">
    <h3>Смена пароля</h3>
    <select bind:value={pwChange.name} disabled={busy}>
      <option value="">— пользователь —</option>
      {#each items as it (it.username)}
        <option value={it.username}>{it.username}</option>
      {/each}
    </select>
    <input type="password" size="20" bind:value={pwChange.password} placeholder="новый пароль" disabled={busy} />
    <button onclick={changePw} disabled={busy || !pwChange.name || pwChange.password.length < 4}>Сменить</button>
  </div>
  <table class="grid">
    <thead>
      <tr>
        <th>Логин</th>
        <th>Роль</th>
        <th>Активен</th>
        <th>Создан</th>
        <th></th>
      </tr>
    </thead>
    <tbody>
      {#each items as it (it.username)}
        <tr>
          <td>{it.username}</td>
          <td>{#if it.is_admin}<span class="badge">admin</span>{/if}</td>
          <td>
            <button onclick={() => toggle(it, 'is_active')} disabled={busy} class="ghost">
              {it.is_active ? 'да' : 'нет'}
            </button>
          </td>
          <td class="muted small">{it.created}</td>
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
  .card h3 { margin-top: 0; }
  button.ghost { background: transparent; color: inherit; }
  button.danger { background: #a33; color: #fff; border-color: #a33; }
  .small { font-size: 0.8rem; }
</style>
