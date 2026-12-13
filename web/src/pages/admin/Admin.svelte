<script>
  import { navigate } from '../../router.js'
  import { session } from '../../auth.js'
import AdminSettings from './AdminSettings.svelte'
import AdminBooks from './AdminBooks.svelte'
import AdminCatalog from './AdminCatalog.svelte'
  import AdminUsers from './AdminUsers.svelte'
  import AdminTorrent from './AdminTorrent.svelte'
  import AdminTelebot from './AdminTelebot.svelte'
  import AdminProxy from './AdminProxy.svelte'

  let { params } = $props()

  let tab = $state(params.tab || 'settings')

  $effect(() => {
    tab = params.tab || 'settings'
  })

  const tabs = [
    ['settings', 'Настройки'],
    ['books', 'Книги'],
    ['catalog', 'Каталог'],
    ['users', 'Пользователи'],
    ['torrent', 'Torrent'],
    ['telebot', 'Телеграм-бот'],
    ['proxy', 'Прокси'],
  ]

  function go(name) {
    navigate(`/admin?tab=${name}`)
  }
</script>

<h1>Админка</h1>
{#if !$session.is_admin}
  <div class="card">
    {#if $session.authenticated}
      Раздел доступен только администратору.
    {:else}
      Нужно войти, чтобы открыть админку.
    {/if}
  </div>
{:else}
  <div class="tabs">
    {#each tabs as [name, label]}
      <button class:current={tab === name} onclick={() => go(name)}>{label}</button>
    {/each}
  </div>

  {#if tab === 'settings'}
    <AdminSettings />
  {:else if tab === 'books'}
    <AdminBooks />
  {:else if tab === 'catalog'}
    <AdminCatalog />
  {:else if tab === 'users'}
    <AdminUsers />
  {:else if tab === 'torrent'}
    <AdminTorrent />
  {:else if tab === 'telebot'}
    <AdminTelebot />
  {:else if tab === 'proxy'}
    <AdminProxy />
  {:else}
    <div class="card">Неизвестная вкладка</div>
  {/if}
{/if}

<style>
  .tabs { display: flex; gap: 0.4rem; margin-bottom: 1rem; flex-wrap: wrap; }
  .tabs button { background: transparent; color: inherit; }
  .tabs button.current { background: var(--accent); color: #111; border-color: var(--accent); }
</style>
