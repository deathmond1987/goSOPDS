<script>
  import Link from './Link.svelte'
  import { session, logout } from '../auth.js'
</script>

<nav>
  <Link href="/">Главная</Link>
  <Link href="/catalog">Каталог</Link>
  <Link href="/search">Поиск</Link>
  <Link href="/authors">Авторы</Link>
  <Link href="/series">Серии</Link>
  <Link href="/genres">Жанры</Link>
  {#if $session.authenticated}
    <Link href="/shelf">Полка</Link>
    <Link href="/admin">Админка</Link>
  {:else}
    <Link href="/login">Войти</Link>
  {/if}
</nav>

{#if $session.authenticated}
  <span class="user">
    {$session.username}{#if $session.is_admin} <span class="badge">admin</span>{/if}
    <button onclick={() => logout()}>Выйти</button>
  </span>
{/if}

<style>
  .user { margin-left: auto; display: flex; gap: 0.5rem; align-items: center; color: var(--muted); font-size: 0.9rem; }
  .user button { padding: 0.2rem 0.5rem; font-size: 0.85rem; }
</style>