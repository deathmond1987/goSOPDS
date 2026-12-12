<script>
  import { api, langNames } from '../api.js'
  import Link from '../components/Link.svelte'
  import SearchForm from '../components/SearchForm.svelte'
  import Pagination from '../components/Pagination.svelte'

  let { kind, params } = $props()

  const types = [
    ['m', 'Содержит'],
    ['b', 'С начала'],
    ['e', 'Точно'],
  ]

  let data = $state(null)
  let error = $state('')
  let token = 0

  $effect(() => {
    const t = ++token
    data = null
    error = ''
    const fn = kind === 'authors' ? api.authors : api.series
    fn({ ...params })
      .then((d) => {
        if (t === token) data = d
      })
      .catch((e) => {
        if (t === token) error = e.message
      })
  })

  function build(page) {
    const q = new URLSearchParams({ ...params, page: String(page) })
    return `/${kind}?${q}`
  }

  function searchHref(name) {
    const typ = kind === 'authors' ? 'a' : 's'
    return `/search?searchtype=${typ}&searchterms=${encodeURIComponent(name)}`
  }
</script>

<h1>{kind === 'authors' ? 'Авторы' : 'Серии'}</h1>
<SearchForm
  action={`/${kind}`}
  types={types}
  initialType={params.searchtype || 'm'}
  initialTerms={params.searchterms || ''}
/>
{#if error}
  <div class="card">Ошибка: {error}</div>
{:else if !data}
  <div class="skeleton" style="height: 240px"></div>
{:else}
  <p class="muted">Всего: {data.total} (стр. {data.page} из {data.pages || 1})</p>
  <div class="card">
    {#if data.items.length}
      <table class="grid">
        <tbody>
          {#each data.items as it (it.name)}
            <tr>
              <td><Link href={searchHref(it.name)}>{it.name}</Link></td>
              <td class="muted">{langNames[it.lang_code] || it.lang_code}</td>
              <td>{it.book_count}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {:else}
      <p class="muted">Пусто</p>
    {/if}
  </div>
  <Pagination page={data.page} pages={data.pages} build={build} />
{/if}
