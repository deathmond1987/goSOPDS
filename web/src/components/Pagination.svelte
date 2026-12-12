<script>
  import Link from './Link.svelte'

  let { page = 1, pages = 0, build } = $props()

  function range(a, b) {
    return Array.from({ length: b - a + 1 }, (_, i) => a + i)
  }

  function visible() {
    if (pages <= 10) return range(1, pages)
    const set = new Set([1, 2, page - 1, page, page + 1, pages - 1, pages])
    return [...set].filter((p) => p >= 1 && p <= pages).sort((a, b) => a - b)
  }
</script>

{#if pages > 1}
  <div class="pager">
    {#if page > 1}
      <Link href={build(page - 1)}>назад</Link>
    {/if}
    {#each visible() as p}
      {#if p === page}
        <span class="current">{p}</span>
      {:else}
        <Link href={build(p)}>{p}</Link>
      {/if}
    {/each}
    {#if page < pages}
      <Link href={build(page + 1)}>вперед</Link>
    {/if}
  </div>
{/if}
