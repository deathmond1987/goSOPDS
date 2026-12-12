<script>
  import { api } from '../api.js'
  import Link from '../components/Link.svelte'
  import Breadcrumbs from '../components/Breadcrumbs.svelte'
  import BookList from '../components/BookList.svelte'
  import Pagination from '../components/Pagination.svelte'

  let { params } = $props()

  let data = $state(null)
  let error = $state('')
  let token = 0

  $effect(() => {
    const t = ++token
    data = null
    error = ''
    api
      .catalog({ ...params })
      .then((d) => {
        if (t === token) data = d
      })
      .catch((e) => {
        if (t === token) error = e.message
      })
  })

  function build(page) {
    const q = new URLSearchParams({ ...params, page: String(page) })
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
    <div class="card dirlist">
      {#each data.children as c}
        <div>
          <Link href={`/catalog?cat=${encodeURIComponent(c.path)}`}>&mdash; {c.name}</Link>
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
