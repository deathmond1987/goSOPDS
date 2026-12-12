<script>
  import Link from './Link.svelte'

  let { crumbs = [] } = $props()

  function catHref(path) {
    if (path === '.') return '/catalog'
    return `/catalog?cat=${encodeURIComponent(path)}`
  }
</script>

{#if crumbs.length > 0}
  <div class="crumbs">
    {#each crumbs as c, i}
      {#if i > 0}
        <span> → </span>
      {/if}
      <Link href={catHref(c.path)}>{c.name}</Link>
    {/each}
  </div>
{/if}
