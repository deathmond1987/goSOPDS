<script>
  import { navigate } from '../router.js'

  let {
    action = '/search',
    types = [
      ['m', 'Содержит'],
      ['b', 'С начала'],
    ],
    initialType = 'm',
    initialTerms = '',
  } = $props()

  let type = $state('')
  let terms = $state('')

  $effect(() => {
    type = initialType
    terms = initialTerms
  })

  function submit(e) {
    e.preventDefault()
    const q = new URLSearchParams({ searchtype: type, searchterms: terms })
    navigate(`${action}?${q}`)
  }
</script>

<form class="search" onsubmit={submit}>
  <select bind:value={type}>
    {#each types as [v, label]}
      <option value={v}>{label}</option>
    {/each}
  </select>
  <input placeholder="Поиск..." bind:value={terms} />
  <button type="submit">Найти</button>
</form>
