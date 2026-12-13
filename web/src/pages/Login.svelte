<script>
  import { navigate } from '../router.js'
  import { session, login } from '../auth.js'

  let { params } = $props()

  let username = $state('')
  let password = $state('')
  let error = $state('')
  let busy = $state(false)

  // next принимает только внутренний путь того же origin: «//host» и «/\host»
  // — кросс-домены, history.pushState на них бросает SecurityError.
  function target() {
    const next = params.next
    if (typeof next !== 'string' || !next.startsWith('/')) return '/shelf'
    try {
      const url = new URL(next, location.origin)
      if (url.origin !== location.origin) return '/shelf'
      return url.pathname + url.search + url.hash
    } catch {
      return '/shelf'
    }
  }

  $effect(() => {
    if ($session.authenticated) {
      navigate(target())
    }
  })

  async function submit(e) {
    e.preventDefault()
    error = ''
    busy = true
    try {
      await login(username, password)
      navigate(target())
    } catch (err) {
      error = err.message
    } finally {
      busy = false
    }
  }
</script>

<h1>Вход</h1>
<div class="card loginwrap">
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
  .loginwrap {
    max-width: 26rem;
  }
  .loginform {
    display: flex;
    flex-direction: column;
    gap: 0.9rem;
  }
  .loginform label {
    display: flex;
    flex-direction: column;
    gap: 0.3rem;
    font-size: 0.9rem;
    color: var(--muted);
    font-weight: 550;
  }
  .loginform button {
    margin-top: 0.3rem;
    padding: 0.55rem;
    border-radius: var(--radius-sm);
  }
  .error {
    color: var(--danger);
    font-size: 0.9rem;
    background: color-mix(in srgb, var(--danger) 10%, transparent);
    border: 1px solid color-mix(in srgb, var(--danger) 35%, transparent);
    border-radius: var(--radius-sm);
    padding: 0.5rem 0.75rem;
  }
</style>