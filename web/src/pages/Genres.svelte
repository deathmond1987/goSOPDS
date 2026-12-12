<script>
  import { api } from '../api.js'
  import Link from '../components/Link.svelte'

  let { params } = $props()

  let data = $state(null)
  let error = $state('')
  let token = 0

  $effect(() => {
    const t = ++token
    data = null
    error = ''
    api
      .genres({ ...params })
      .then((d) => {
        if (t === token) data = d
      })
      .catch((e) => {
        if (t === token) error = e.message
      })
  })
</script>

<h1>Жанры</h1>
{#if error}
  <div class="card">Ошибка: {error}</div>
{:else if !data}
  <div class="card">Загрузка...</div>
{:else}
  {#if params.section}
    <p><Link href="/genres">&larr; Все секции</Link></p>
  {/if}
  <div class="card dirlist">
    {#if !data.items.length}
      <p class="muted">Пусто</p>
    {/if}
    {#each data.items as it}
      <div>
        {#if it.genre}
          <Link href={`/search?searchtype=g&searchterms=${encodeURIComponent(it.genre)}`}>
            {it.subsection}
          </Link>
        {:else}
          <Link href={`/genres?section=${encodeURIComponent(it.section)}`}>{it.section}</Link>
        {/if}
        <span class="muted"> ({it.book_count})</span>
      </div>
    {/each}
  </div>
{/if}
