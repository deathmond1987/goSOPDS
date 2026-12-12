<script>
  import { navigate } from '../router.js'
  import { session, login } from '../auth.js'

  let { params } = $props()

  let username = $state('')
  let password = $state('')
  let error = $state('')
  let busy = $state(false)

  $effect(() => {
    if ($session.authenticated) {
      navigate(params.next || '/shelf')
    }
  })

  async function submit(e) {
    e.preventDefault()
    error = ''
    busy = true
    try {
      await login(username, password)
      navigate(params.next || '/shelf')
    } catch (err) {
      error = err.message
    } finally {
      busy = false
    }
  }
</script>

<h1>Вход</h1>
<div class="card">
  <form onsubmit={submit} class="loginform">
    <label>
      Имя пользователя
      <input bind:value={username} autocomplete="username" required />
    </label>
    <label>
      Пароль
      <input type="password" bind:value={password} autocomplete="current-password" required />
    </label>
    {#if error}
      <div class="error">Ошибка: {error}</div>
    {/if}
    <button disabled={busy}>{busy ? 'Вход...' : 'Войти'}</button>
  </form>
</div>

<style>
  .loginform { display: flex; flex-direction: column; gap: 0.7rem; max-width: 22rem; }
  .loginform label { display: flex; flex-direction: column; gap: 0.25rem; font-size: 0.9rem; color: var(--muted); }
  .error { color: #f38ba8; font-size: 0.9rem; }
</style>