<script>
  import Link from './Link.svelte'

  let { books = [] } = $props()

  function seriesText(b) {
    return b.series.map((s) => `${s.ser}${s.no ? ` #${s.no}` : ''}`).join(', ')
  }

  function genreText(b) {
    return b.genres.map((g) => g.subsection).join(', ')
  }

  function sizeText(b) {
    return `${Math.round(b.filesize / 1024)} КБ`
  }
</script>

{#each books as b (b.uid)}
  <div class="book">
    <a href={`/book/${b.uid}`}><img src={`/thumb/${b.uid}`} alt="" loading="lazy" /></a>
    <div class="meta">
      <div class="title">
        <Link href={`/book/${b.uid}`}>{b.title}</Link>
        {#if b.doubles}
          <span class="badge">x{b.doubles}</span>
        {/if}
      </div>
      <div class="sub">
        {b.authors.join(', ')}
        {#if b.series.length} | {seriesText(b)}{/if}
        {#if b.genres.length} | {genreText(b)}{/if}
      </div>
      <div class="sub muted">{b.docdate} | {b.ext} | {sizeText(b)}</div>
      <div class="links">
        <a href={b.links.download0}>Скачать</a>
        {#if b.links.download1}
          <a href={b.links.download1}>Скачать (архив)</a>
        {/if}
        {#if b.links.convert_epub}
          <a href={b.links.convert_epub}>EPUB</a>
        {/if}
        {#if b.links.convert_mobi}
          <a href={b.links.convert_mobi}>MOBI</a>
        {/if}
        {#if b.links.viewhtml}
          <a href={b.links.viewhtml} target="_blank">Полистать</a>
        {/if}
      </div>
    </div>
  </div>
{/each}
