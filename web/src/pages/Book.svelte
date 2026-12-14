<script>
  import { api } from '../api.js'
  import { session } from '../auth.js'
  import Breadcrumbs from '../components/Breadcrumbs.svelte'
  import Link from '../components/Link.svelte'

  let { uid } = $props()

  let data = $state(null)
  let error = $state('')
  let token = 0

  $effect(() => {
    const t = ++token
    data = null
    error = ''
    api
      .book(uid)
      .then((d) => {
        if (t === token) data = d
      })
      .catch((e) => {
        if (t === token) error = e.message
      })
  })

  function seriesText() {
    return data.book.series.map((s) => `${s.ser}${s.no ? ` #${s.no}` : ''}`).join(', ')
  }

  async function toggleShelf() {
    try {
      if (data.book.on_shelf) {
        await api.shelfDel(data.book.uid)
        data.book.on_shelf = false
        data.book.readtime = ''
      } else {
        await api.shelfAdd(data.book.uid)
        data.book.on_shelf = true
      }
    } catch (e) {
      error = e.message
    }
  }
</script>

{#if error}
  <div class="card">Ошибка: {error}</div>
{:else if !data}
  <div class="skeleton" style="height: 320px"></div>
{:else}
  <Breadcrumbs crumbs={data.breadcrumbs} />
  <div class="card bookdetail">
    <img class="cover" src={`/thumb/${data.book.uid}`} alt="" loading="lazy" />
    <div class="info">
      <h1>
        {data.book.title}
        {#if data.book.on_shelf}<span class="badge">На полке</span>{/if}
      </h1>
      <div class="sub">{data.book.authors.join(', ')}</div>
      {#if data.book.series.length}
        <div class="sub">Серия: {seriesText()}</div>
      {/if}
      {#if data.book.genres.length}
        <div class="sub">Жанры: {data.book.genres.map((g) => g.subsection).join(', ')}</div>
      {/if}
      <div class="sub muted small">
        {data.book.docdate} | {data.book.ext} | {data.book.filename}
      </div>
      <p class="annotation">{data.book.annotation || 'Аннотация отсутствует'}</p>
      <div class="links">
        <a class="primary" href={data.book.links.download0}>Скачать</a>
        {#if data.book.links.download1}
          <a href={data.book.links.download1}>Скачать (архив)</a>
        {/if}
        {#if data.book.links.convert_epub}
          <a href={data.book.links.convert_epub}>Конвертировать в EPUB</a>
        {/if}
        {#if data.book.links.convert_epub3}
          <a href={data.book.links.convert_epub3}>Конвертировать в EPUB 3</a>
        {/if}
        {#if data.book.links.convert_kfx}
          <a href={data.book.links.convert_kfx}>Конвертировать в KFX</a>
        {/if}
        {#if data.book.links.viewhtml}
          <Link href={`/read/${data.book.uid}`}>Полистать</Link>
        {/if}
        {#if $session.authenticated}
          <button onclick={toggleShelf}>{data.book.on_shelf ? 'Убрать с полки' : 'На полку'}</button>
        {/if}
      </div>
    </div>
  </div>
{/if}

<style>
  .bookdetail {
    display: flex;
    gap: 1.5rem;
    align-items: flex-start;
  }
  .cover {
    width: 190px;
    max-width: 40%;
    aspect-ratio: 2 / 3;
    object-fit: cover;
    border-radius: var(--radius-sm);
    background: var(--bg-soft);
    border: 1px solid var(--border-soft);
    box-shadow: var(--shadow-lg);
    flex-shrink: 0;
  }
  .info {
    flex: 1;
    min-width: 0;
  }
  .info h1 {
    font-size: 1.5rem;
    margin-bottom: 0.4rem;
  }
  .sub {
    color: var(--muted);
    font-size: 0.95rem;
    margin-top: 0.15rem;
  }
  .annotation {
    margin: 0.9rem 0;
  }
  .links {
    display: flex;
    gap: 0.45rem;
    flex-wrap: wrap;
  }
  .links a,
  .links button {
    padding: 0.35rem 0.9rem;
    border-radius: 999px;
    font-size: 0.88rem;
    font-weight: 600;
    border: 1px solid var(--border);
    background: var(--bg-soft);
    color: var(--fg);
    cursor: pointer;
    transition:
      border-color 0.15s ease,
      color 0.15s ease,
      background-color 0.15s ease;
  }
  .links a:hover,
  .links button:hover {
    border-color: var(--accent);
    color: var(--accent);
    text-decoration: none;
    background: color-mix(in srgb, var(--accent) 10%, transparent);
  }
  .links a.primary {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--accent-fg);
  }
  .links a.primary:hover {
    background: var(--accent-strong);
    border-color: var(--accent-strong);
    color: var(--accent-fg);
  }
  @media (max-width: 640px) {
    .bookdetail {
      flex-direction: column;
    }
    .cover {
      width: 150px;
      max-width: 100%;
    }
  }
</style>