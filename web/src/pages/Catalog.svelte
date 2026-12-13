<script>
  import { api } from '../api.js'
  import Link from '../components/Link.svelte'
  import Breadcrumbs from '../components/Breadcrumbs.svelte'
  import BookList from '../components/BookList.svelte'
  import Pagination from '../components/Pagination.svelte'

  let { params } = $props()

  let data = $state(null)
  let error = $state('')
  let resolved = $state(null)
  let token = 0

  const MAX_DESCEND = 8

  async function resolve(p) {
    let cur = { ...p }
    let d = null
    for (let i = 0; i < MAX_DESCEND; i++) {
      d = await api.catalog({ ...cur })
      if (!d.total_books && d.children.length === 1) {
        cur = { ...cur, cat: d.children[0].path, page: '1' }
        continue
      }
      break
    }
    return { params: cur, data: d }
  }

  $effect(() => {
    const t = ++token
    data = null
    error = ''
    resolved = null
    resolve({ ...params })
      .then((r) => {
        if (t !== token) return
        data = r.data
        resolved = r.params
      })
      .catch((e) => {
        if (t === token) error = e.message
      })
  })

  function build(page) {
    const q = new URLSearchParams({ ...(resolved || params), page: String(page) })
    return `/catalog?${q}`
  }
</script>

<h1>Каталог</h1>
{#if error}
  <div class="card">Ошибка: {error}</div>
{:else if !data}
  <div class="card">Загрузка...</div>
{:else}
  <Breadcrumbs crumbs={data.breadcrumbs} />
  {#if data.children.length}
    <div class="dirlist">
      {#each data.children as c}
        <div>
          <Link href={`/catalog?cat=${encodeURIComponent(c.path)}`}>{c.name}</Link>
        </div>
      {/each}
    </div>
  {/if}
  <p class="muted">Книг в каталоге: {data.total_books} (стр. {data.page} из {data.pages || 1})</p>
  <div class="card">
    {#if data.books.length}
      <BookList books={data.books} />
    {:else}
      <p class="muted">Пусто</p>
    {/if}
  </div>
  <Pagination page={data.page} pages={data.pages} build={build} />
{/if}
