<script>
  import { route } from './router.js'
  import Link from './components/Link.svelte'
  import Menu from './components/Menu.svelte'
  import Home from './pages/Home.svelte'
  import Search from './pages/Search.svelte'
  import Catalog from './pages/Catalog.svelte'
  import Book from './pages/Book.svelte'
  import Read from './pages/Read.svelte'
  import People from './pages/People.svelte'
  import Genres from './pages/Genres.svelte'
  import Select from './pages/Select.svelte'
  import Admin from './pages/admin/Admin.svelte'
  import Login from './pages/Login.svelte'
  import Shelf from './pages/Shelf.svelte'

  let { path, query } = $derived($route)
  let uid = $derived(path.match(/^\/book\/(\d+)$/)?.[1] ?? null)
  let readUid = $derived(path.match(/^\/read\/(\d+)$/)?.[1] ?? null)
</script>

<header>
  <Link class="brand" href="/">HomeLib</Link>
  <Menu />
</header>

<main>
  {#if path === '/'}
    <Home />
  {:else if path === '/search'}
    <Search params={query} />
  {:else if path === '/catalog'}
    <Catalog params={query} />
  {:else if uid}
    <Book uid={uid} />
  {:else if readUid}
    <Read uid={readUid} />
  {:else if path === '/authors'}
    <People kind="authors" params={query} />
  {:else if path === '/series'}
    <People kind="series" params={query} />
  {:else if path === '/genres'}
    <Genres params={query} />
  {:else if path === '/select'}
    <Select params={query} />
  {:else if path === '/login'}
    <Login params={query} />
  {:else if path === '/shelf'}
    <Shelf params={query} />
  {:else if path === '/admin'}
    <Admin params={query} />
  {:else}
    <div class="card">Страница не найдена</div>
  {/if}
</main>

<footer>
  HomeLib — OPDS-каталог вашей библиотеки
</footer>