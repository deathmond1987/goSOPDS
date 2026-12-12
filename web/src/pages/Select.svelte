<script>
  import { api } from '../api.js'
  import Link from '../components/Link.svelte'
  import { navigate } from '../router.js'

  let { params } = $props()

  let kind = $state(params.kind || 'books')
  let lang = $state(params.lang || '0')
  let chars = $state(params.chars || '')

  $effect(() => {
    kind = params.kind || 'books'
    lang = params.lang || '0'
    chars = params.chars || ''
  })

  let data = $state(null)
  let error = $state('')
  let split = $state(300)
  let token = 0

  $effect(() => {
    const t = ++token
    data = null
    error = ''
    api
      .facets({ kind, lang, chars })
      .then((d) => {
        if (t === token) {
          data = d
          if (d.splititems) split = d.splititems
        }
      })
      .catch((e) => {
        if (t === token) error = e.message
      })
  })

  function apply() {
    const q = new URLSearchParams({ kind, lang, chars })
    navigate(`/select?${q}`)
  }

  function drillHref(key) {
    const q = new URLSearchParams({ kind, lang, chars: key })
    return `/select?${q}`
  }

  function searchHref(key) {
    const enc = encodeURIComponent(key)
    if (kind === 'books') return `/search?searchtype=b&searchterms=${enc}`
    return `/${kind}?searchtype=b&searchterms=${enc}`
  }
</script>

<h1>Поиск по первым буквам</h1>
<form
  class="search"
  onsubmit={(e) => {
    e.preventDefault()
    apply()
  }}
>
  <select bind:value={kind}>
    <option value="books">Книги</option>
    <option value="authors">Авторы</option>
    <option value="series">Серии</option>
  </select>
  <select bind:value={lang}>
    <option value="0">Все языки</option>
    <option value="1">Кириллица</option>
    <option value="2">Латиница</option>
    <option value="3">Цифры</option>
    <option value="9">Другие</option>
  </select>
  <input placeholder="Первые буквы" bind:value={chars} />
  <button type="submit">Применить</button>
</form>
{#if error}
  <div class="card">Ошибка: {error}</div>
{:else if !data}
  <div class="skeleton" style="height: 160px"></div>
{:else}
  <div class="card">
    {#if data.groups.length}
      <div class="facets">
        {#each data.groups as g}
          <span>
            {#if g.count >= split}
              <Link href={drillHref(g.key)}>{g.key}</Link>
            {:else}
              <Link href={searchHref(g.key)}>{g.key}</Link>
            {/if}
            <span class="muted"> ({g.count})</span>
          </span>
        {/each}
      </div>
    {:else}
      <p class="muted">Пусто</p>
    {/if}
  </div>
{/if}
