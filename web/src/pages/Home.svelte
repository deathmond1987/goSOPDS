<script>
  import { api } from '../api.js'
  import Link from '../components/Link.svelte'
  import SearchForm from '../components/SearchForm.svelte'

  let info = $state(null)
  let error = $state('')

  $effect(() => {
    api
      .info()
      .then((d) => (info = d))
      .catch((e) => (error = e.message))
  })
</script>

{#if error}
  <div class="card">Ошибка: {error}</div>
{:else if !info}
  <div class="skeleton" style="height: 220px; margin-bottom: 1rem"></div>
  <div class="skeleton" style="height: 120px"></div>
{:else}
  <div class="hero">
    <h1>{info.title}</h1>
    <p class="subtitle">{info.subtitle}</p>
    <SearchForm />
  </div>

  <div class="card">
    <div class="stats">
      <div class="stat">
        <b>{info.stats.books}</b>
        <span>Книг:</span>
      </div>
      <div class="stat">
        <b>{info.stats.authors}</b>
        <span>Авторов:</span>
      </div>
      <div class="stat">
        <b>{info.stats.series}</b>
        <span>Серий:</span>
      </div>
      <div class="stat">
        <b>{info.stats.genres}</b>
        <span>Жанров:</span>
      </div>
      <div class="stat">
        <b>{info.stats.catalogs}</b>
        <span>Каталогов:</span>
      </div>
      {#if info.stats.lastscan}
        <div class="stat">
          <b>{info.stats.lastscan.slice(0, 10)}</b>
          <span>Сканирование:</span>
        </div>
      {/if}
    </div>
  </div>

  {#if info.random_book}
    <div class="card">
      <h2>Случайная книга</h2>
      <div class="book">
        <img src={`/thumb/${info.random_book.uid}`} alt="" loading="lazy" />
        <div class="meta">
          <div class="title">
            <Link href={`/book/${info.random_book.uid}`}>{info.random_book.title}</Link>
          </div>
          <div class="sub">{(info.random_book.authors || []).join(', ')}</div>
          {#if info.random_book.annotation}
            <p class="annotation">{info.random_book.annotation}</p>
          {/if}
        </div>
      </div>
    </div>
  {/if}

  <div class="card">
    <h2>Поиск по алфавиту</h2>
    <div class="facets">
      {#each info.scripts as s}
        <Link href={`/select?kind=books&lang=${s.code}`}>{s.name}</Link>
      {/each}
    </div>
  </div>
{/if}