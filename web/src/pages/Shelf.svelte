<script>
  import { api } from '../api.js'
  import { session } from '../auth.js'
  import Link from '../components/Link.svelte'
  import Pagination from '../components/Pagination.svelte'

  let { params } = $props()

  let page = $derived(Math.max(1, parseInt(params.page || '1', 10) || 1))
  let data = $state(null)
  let error = $state('')
  let token = 0

  function load() {
    const t = ++token
    data = null
    error = ''
    api
      .books({ searchtype: 'u', page: String(page) })
      .then((d) => {
        if (t === token) data = d
      })
      .catch((e) => {
        if (t === token) error = e.message
      })
  }

  $effect(() => {
    page
    if ($session.authenticated) load()
  })

  async function removeBook(uid) {
    try {
      await api.shelfDel(uid)
      load()
    } catch (e) {
      error = e.message
    }
  }

  async function clearShelf() {
    try {
      await api.shelfClear()
      load()
    } catch (e) {
      error = e.message
    }
  }

  function fmtReadTime(v) {
    if (!v) return '—'
    const d = new Date(v)
    return Number.isNaN(d.getTime()) ? v : d.toLocaleString()
  }
</script>

<h1>Полка</h1>

{#if !$session.authenticated}
  <div class="card">
    Войдите, чтобы видеть свою полку: <Link href="/login">Войти</Link>
  </div>
{:else if error}
  <div class="card">Ошибка: {error}</div>
{:else if !data}
  <div class="skeleton" style="height: 240px"></div>
{:else}
  {#if data.items.length}
    <div class="card">
      <div class="shelfhead">
        <span>Книг на полке: {data.total}</span>
        <button class="danger" onclick={clearShelf}>Очистить полку</button>
      </div>
      {#each data.items as b (b.uid)}
        <div class="book">
          <a href={`/book/${b.uid}`}><img src={`/thumb/${b.uid}`} alt="" loading="lazy" /></a>
          <div class="meta">
            <div class="title"><Link href={`/book/${b.uid}`}>{b.title}</Link></div>
            <div class="sub">{b.authors.join(', ')}</div>
            <div class="sub muted">Добавлено: {fmtReadTime(b.readtime)}</div>
            <div class="links">
              <a href={b.links.download0}>Скачать</a>
              <button onclick={() => removeBook(b.uid)}>Убрать с полки</button>
            </div>
          </div>
        </div>
      {/each}
      <Pagination page={data.page} pages={data.pages} build={(p) => `/shelf?page=${p}`} />
    </div>
  {:else}
    <div class="card">
      Полка пуста. Книги попадают сюда при скачивании или по кнопке «На полку» на странице книги.
    </div>
  {/if}
{/if}

<style>
  .shelfhead { display: flex; justify-content: space-between; align-items: center; margin-bottom: 0.6rem; color: var(--muted); }
  .shelfhead button { font-size: 0.85rem; padding: 0.25rem 0.6rem; }
</style>