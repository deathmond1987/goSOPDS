<script>
  import { api } from '../../api.js'
  import Link from '../../components/Link.svelte'

  let searchtype = $state('all')
  let searchterms = $state('')
  let page = $state(1)
  let data = $state(null)
  let error = $state('')
  let msg = $state('')
  let busy = $state(false)
  let editBusy = $state(false)
  let edit = $state(null)
  let editErr = $state('')
  let dlgEl = $state(null)
  let token = 0
  let controller = null
  let searchTimer = null

  $effect(() => {
    const d = dlgEl
    if (!d) return
    if (edit && !d.open) {
      d.showModal()
    } else if (!edit && d.open) {
      d.close()
    }
  })

  async function load() {
    return fetchPage(searchtype, searchterms, page)
  }

  async function fetchPage(st, sr, p) {
    const t = ++token
    if (controller) controller.abort()
    controller = new AbortController()
    try {
      const d = await api.adminBooks({ searchtype: st, searchterms: sr, page: p, limit: 50 }, controller.signal)
      if (t === token) {
        data = d
        error = ''
      }
    } catch (e) {
      if (t === token) error = e.message
    }
  }

  function cancelPendingSearch() {
    if (searchTimer) {
      clearTimeout(searchTimer)
      searchTimer = null
    }
  }

  $effect(() => {
    const st = searchtype
    const sr = searchterms
    page = 1
    searchTimer = setTimeout(() => fetchPage(st, sr, 1), 300)
    return () => clearTimeout(searchTimer)
  })

  function submit() {
    cancelPendingSearch()
    fetchPage(searchtype, searchterms, page)
  }

  function back() {
    cancelPendingSearch()
    page = Math.max(1, page - 1)
    fetchPage(searchtype, searchterms, page)
  }

  function forward() {
    cancelPendingSearch()
    page = page + 1
    fetchPage(searchtype, searchterms, page)
  }

  function fmtSize(n) {
    if (n >= 1048576) return (n / 1048576).toFixed(1) + ' МБ'
    if (n >= 1024) return Math.round(n / 1024) + ' КБ'
    return n + ' Б'
  }

  async function openEdit(b) {
    if (editBusy || (edit && edit.uid === b.uid)) return
    editBusy = true
    msg = ''
    try {
      const d = await api.adminBook(b.uid)
      editErr = ''
      edit = {
        uid: b.uid,
        title: d.book.title,
        annotation: d.book.annotation || '',
        docdate: d.book.docdate || '',
        avail: d.book.avail,
      }
    } catch (e) {
      msg = 'Ошибка: ' + e.message
    } finally {
      editBusy = false
    }
  }

  function closeEdit() {
    edit = null
    editErr = ''
  }

  function backdropClick(e) {
    if (e.target === dlgEl) closeEdit()
  }

  async function saveEdit() {
    busy = true
    msg = ''
    editErr = ''
    try {
      await api.adminSaveBook(edit.uid, {
        title: edit.title,
        annotation: edit.annotation,
        docdate: edit.docdate,
        avail: Number(edit.avail),
      })
      msg = 'Сохранено'
      edit = null
      editErr = ''
      await load()
    } catch (e) {
      editErr = 'Ошибка: ' + e.message
    } finally {
      busy = false
    }
  }

  async function del(b) {
    if (!confirm(`Удалить «${b.title}» логически (avail=0)?`)) return
    busy = true
    msg = ''
    try {
      await api.adminDeleteBook(b.uid)
      msg = 'Удалено (avail=0)'
      if (edit && edit.uid === b.uid) edit = null
      await load()
    } catch (e) {
      msg = 'Ошибка: ' + e.message
    } finally {
      busy = false
    }
  }
</script>

<form class="search" onsubmit={(e) => { e.preventDefault(); submit() }}>
  <select bind:value={searchtype}>
    <option value="all">Все книги</option>
    <option value="m">Поиск по заголовку</option>
    <option value="b">С начала заголовка</option>
    <option value="a">По автору</option>
    <option value="s">По серии</option>
    <option value="g">По жанру</option>
  </select>
  <input type="text" bind:value={searchterms} placeholder="поисковый запрос" />
  <button type="submit" disabled={busy}>Найти</button>
</form>

{#if msg}
  <p class="muted">{msg}</p>
{/if}

{#if error}
  <div class="card">Ошибка: {error}</div>
{:else if !data}
  <div class="card">Загрузка...</div>
{:else}
  <table class="grid">
    <thead>
      <tr>
        <th>UID</th>
        <th>Заголовок</th>
        <th>Каталог</th>
        <th>Размер</th>
        <th>Статус</th>
        <th></th>
      </tr>
    </thead>
    <tbody>
      {#if !data.items.length}
        <tr><td colspan="6" class="muted">Пусто</td></tr>
      {/if}
      {#each data.items as b (b.uid)}
        <tr>
          <td>{b.uid}</td>
          <td>
            <Link href={`/book/${b.uid}`}>{b.title}</Link>
            <div class="muted small">{b.authors ? b.authors.join(', ') : ''}</div>
          </td>
          <td class="muted small">{b.catalog}</td>
          <td class="muted small">{fmtSize(b.filesize)}</td>
          <td>
            {#if b.avail === 0}
              <span class="badge">удалена</span>
            {:else}
              <span class="badge ok">avail={b.avail}</span>
            {/if}
          </td>
          <td class="acts">
            <button class="act" onclick={() => openEdit(b)} disabled={busy || editBusy}>Правка</button>
            <button class="act danger" onclick={() => del(b)} disabled={busy}>Удалить</button>
          </td>
        </tr>
      {/each}
    </tbody>
  </table>
  <div class="pager">
    <button onclick={back} disabled={page <= 1 || busy}>&larr; Назад</button>
    <span>Стр. {data.page} из {data.pages || 1} (всего {data.total})</span>
    <button onclick={forward} disabled={page >= data.pages || busy}>Вперёд &rarr;</button>
  </div>
{/if}

<dialog bind:this={dlgEl} class="editdialog" onclose={closeEdit} onclick={backdropClick}>
  {#if edit}
    <h3>Правка книги #{edit.uid}</h3>
    <label>Заголовок
      <input type="text" class="title" autofocus bind:value={edit.title} disabled={busy} />
    </label>
    <label>Дата
      <input type="text" size="12" bind:value={edit.docdate} disabled={busy} placeholder="2020-01-01" />
    </label>
    <label>Доступность
      <select bind:value={edit.avail} disabled={busy}>
        <option value={2}>2 — есть</option>
        <option value={1}>1 — есть (просто)</option>
        <option value={0}>0 — удалена</option>
      </select>
    </label>
    <label>Аннотация
      <textarea rows="6" bind:value={edit.annotation} disabled={busy}></textarea>
    </label>
    {#if editErr}
      <p class="editerr">{editErr}</p>
    {/if}
    <div class="editbtns">
      <button onclick={saveEdit} disabled={busy}>Сохранить</button>
      <button onclick={closeEdit} disabled={busy} class="ghost">Отмена</button>
    </div>
  {/if}
</dialog>

<style>
  .editdialog {
    background: var(--card);
    color: var(--fg);
    border: 1px solid var(--border-soft);
    border-radius: var(--radius);
    padding: 1.1rem 1.25rem;
    max-width: min(92vw, 640px);
    max-height: 90vh;
    overflow: auto;
    box-shadow: var(--shadow-lg);
  }
  .editdialog::backdrop {
    background: rgb(0 0 0 / 0.45);
  }
  .editdialog label { display: block; margin: 0.4rem 0; }
  .editdialog .title { width: 100%; box-sizing: border-box; }
  .editdialog textarea { width: 100%; box-sizing: border-box; }
  .editerr { color: var(--danger); }
  .editbtns { margin-top: 0.8rem; display: flex; gap: 0.5rem; }
  button.ghost { background: transparent; color: inherit; }
  .badge.ok { color: var(--accent); }
  .small { font-size: 0.8rem; }
  .acts { white-space: nowrap; }
  .acts .act { min-width: 7rem; }
</style>
