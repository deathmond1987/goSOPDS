<script>
  import { api } from '../api.js'
  import SearchForm from '../components/SearchForm.svelte'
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
      .books({ ...params })
      .then((d) => {
        if (t === token) data = d
      })
      .catch((e) => {
        if (t === token) error = e.message
      })
  })

  function build(page) {
    const q = new URLSearchParams({ ...params, page: String(page) })
    return `/search?${q}`
  }
</script>

<h1>Поиск</h1>
<SearchForm
  action="/search"
  initialType={params.searchtype || 'm'}
  initialTerms={params.searchterms || ''}
/>
{#if error}
  <div class="card">Ошибка: {error}</div>
{:else if !data}
  <div class="skeleton" style="height: 240px"></div>
{:else}
  <p class="muted">
    Найдено: {data.total} (стр. {data.page} из {data.pages || 1})
  </p>
  <div class="card">
    {#if data.items.length}
      <BookList books={data.items} />
    {:else}
      <p class="muted">Ничего не найдено</p>
    {/if}
  </div>
  <Pagination page={data.page} pages={data.pages} build={build} />
{/if}
