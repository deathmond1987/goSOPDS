<script>
  import { api } from '../api.js'
  import { session } from '../auth.js'
  import Breadcrumbs from '../components/Breadcrumbs.svelte'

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
  <div class="card">Загрузка...</div>
{:else}
  <Breadcrumbs crumbs={data.breadcrumbs} />
  <div class="card">
    <div class="book">
      <img src={`/thumb/${data.book.uid}`} alt="" loading="lazy" />
      <div class="meta">
        <h1>{data.book.title} {#if data.book.on_shelf}<span class="badge">На полке</span>{/if}</h1>
        <div class="sub">{data.book.authors.join(', ')}</div>
        {#if data.book.series.length}
          <div class="sub">Серия: {seriesText()}</div>
        {/if}
        {#if data.book.genres.length}
          <div class="sub">Жанры: {data.book.genres.map((g) => g.subsection).join(', ')}</div>
        {/if}
        <div class="sub muted">
          {data.book.docdate} | {data.book.ext} | {data.book.filename}
        </div>
        <p class="annotation">{data.book.annotation || 'Аннотация отсутствует'}</p>
        <div class="links">
          <a href={data.book.links.download0}>Скачать</a>
          {#if data.book.links.download1}
            <a href={data.book.links.download1}>Скачать (архив)</a>
          {/if}
          {#if data.book.links.convert_epub}
            <a href={data.book.links.convert_epub}>Конвертировать в EPUB</a>
          {/if}
          {#if data.book.links.convert_mobi}
            <a href={data.book.links.convert_mobi}>Конвертировать в MOBI</a>
          {/if}
          {#if data.book.links.viewhtml}
            <a href={data.book.links.viewhtml} target="_blank">Полистать</a>
          {/if}
          {#if $session.authenticated}
            <button onclick={toggleShelf}>{data.book.on_shelf ? 'Убрать с полки' : 'На полку'}</button>
          {/if}
        </div>
      </div>
    </div>
  </div>
{/if}
