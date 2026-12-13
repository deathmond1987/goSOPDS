<script>
  import { navigate } from '../router.js'

  let { uid } = $props()

  let state = $state('loading')
  let error = $state('')
  let title = $state('')
  let mountEl = $state(null)
  let toc = $state([])
  let tocOpen = $state(false)
  let page = $state(0)
  let pages = $state([])
  let fontPx = $state(Number(localStorage.getItem('readfont')) || 18)

  let srcHolder = null
  let saveTimer = null
  let resizeTimer = null
  let lastWheel = 0
  let animating = false
  let loadToken = 0

  const READER_SCOPE = 'r-scope'
  const ROOT_SEL = new Set(['body', 'html', ':root'])
  const ROOT_DROP = /^(max-width|min-width|width|height|margin|padding|background)/

  function scopeCss(text) {
    return text.replace(/([^{}]+)\{([^{}]*)\}/g, (m, rawSel, decls) => {
      const sels = rawSel
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean)
      if (!sels.length) return m
      const root = sels.every((s) => ROOT_SEL.has(s))
      const scoped = [...new Set(sels.map((s) => (root ? `.${READER_SCOPE}` : `.${READER_SCOPE} ${s}`)))].join(', ')
      const kept = root
        ? decls
            .split(';')
            .filter((d) => d.trim() && !ROOT_DROP.test(d.split(':')[0].trim()))
            .join(';')
        : decls
      return `${scoped}{${kept}}`
    })
  }

  function posKey() {
    return `readpos:${uid}`
  }

  function clampPage(p) {
    return Math.min(Math.max(0, p), Math.max(0, pages.length - 1))
  }

  async function load() {
    const t = ++loadToken
    state = 'loading'
    srcHolder = null
    pages = []
    toc = []
    page = 0
    try {
      const res = await fetch(`/opds/view_html/${uid}/`)
      if (t !== loadToken) return
      if (res.status === 401) {
        state = 'error'
        error = 'Нужно войти'
        return
      }
      if (!res.ok) {
        state = 'error'
        error = 'Читалка доступна только для книг FB2. Скачайте книгу или откройте её на странице книги.'
        return
      }
      const html = await res.text()
      if (t !== loadToken) return
      const doc = new DOMParser().parseFromString(html, 'text/html')
      title = doc.querySelector('.fb2-desc h1')?.textContent?.trim() || doc.title || 'Книга'
      document.getElementById('fb2view-style')?.remove()
      const style = document.createElement('style')
      style.id = 'fb2view-style'
      style.textContent = scopeCss(doc.querySelector('style')?.textContent || '')
      document.head.appendChild(style)
      const holder = document.createElement('div')
      for (const node of doc.body.children) {
        const cls = node.classList
        if (node.tagName === 'SCRIPT') continue
        if (cls?.contains('toolbar') || cls?.contains('top-link') || cls?.contains('toc')) continue
        holder.appendChild(node)
      }
      srcHolder = holder
      state = 'ready'
    } catch (e) {
      if (t !== loadToken) return
      state = 'error'
      error = e.message
    }
  }

  function mkPage(parent) {
    const d = document.createElement('div')
    d.className = 'rpage'
    parent.appendChild(d)
    return d
  }

  function applyFont(el) {
    el.style.fontSize = fontPx + 'px'
    el.style.fontFamily = "Georgia,'Times New Roman',serif"
    el.style.lineHeight = '1.55'
  }

  function buildPages() {
    if (!mountEl || !srcHolder) return
    const w = mountEl.clientWidth
    const h = mountEl.clientHeight
    if (!w || !h) return
    applyFont(mountEl)
    const box = document.createElement('div')
    box.style.cssText = `position:fixed;left:-100000px;top:0;width:${w}px;visibility:hidden`
    applyFont(box)
    document.body.appendChild(box)
    const newPages = []
    let cur = mkPage(box)
    const stack = Array.from(srcHolder.children).map((n) => n.cloneNode(true))
    let i = 0
    while (i < stack.length) {
      const node = stack[i]
      cur.appendChild(node)
      if (cur.scrollHeight > h + 1) {
        if (cur.children.length > 1) {
          cur.removeChild(node)
          newPages.push(cur)
          cur = mkPage(box)
          continue
        }
        const kids = Array.from(node.children)
        if (kids.length && node.tagName !== 'IMG' && node.tagName !== 'TABLE') {
          cur.removeChild(node)
          stack.splice(i, 1, ...kids)
          continue
        }
      }
      i++
    }
    if (cur.children.length) newPages.push(cur)
    box.remove()
    pages = newPages
    mountEl.replaceChildren(...pages)
    for (const p of pages) {
      if (p.scrollHeight > p.clientHeight + 2) p.style.overflowY = 'auto'
    }
    toc = Array.from(mountEl.querySelectorAll('h1, h2')).map((el) => ({
      text: el.textContent.trim() || '…',
      depth: el.tagName === 'H1' ? 0 : 1,
      el,
    }))
    showPage(clampPage(page))
  }

  function showPage(p, animate = true) {
    p = clampPage(p)
    const cur = pages[page]
    const instant =
      !animate || animating || !cur || cur.style.display !== 'block' || !mountEl || p === page
    if (instant) {
      pages.forEach((el, i) => {
        el.style.display = i === p ? 'block' : 'none'
        if (i === p) el.scrollTop = 0
      })
      page = p
      scheduleSave()
      return
    }
    const oldEl = cur
    const newEl = pages[p]
    const dir = p > page ? 1 : -1
    animating = true
    newEl.style.display = 'block'
    newEl.style.position = 'absolute'
    newEl.style.inset = '0'
    newEl.style.transform = `translateX(${dir * 100}%)`
    newEl.style.transition = 'none'
    oldEl.style.position = 'absolute'
    oldEl.style.inset = '0'
    mountEl.appendChild(newEl)
    requestAnimationFrame(() => {
      requestAnimationFrame(() => {
        newEl.style.transition = 'transform 0.28s ease'
        oldEl.style.transition = 'transform 0.28s ease'
        newEl.style.transform = 'translateX(0)'
        oldEl.style.transform = `translateX(${-dir * 100}%)`
        let done = false
        const finish = () => {
          if (done) return
          done = true
          newEl.removeEventListener('transitionend', finish)
          oldEl.style.display = 'none'
          for (const el of [oldEl, newEl]) {
            el.style.position = ''
            el.style.inset = ''
            el.style.transform = ''
            el.style.transition = ''
          }
          newEl.scrollTop = 0
          animating = false
          page = p
          scheduleSave()
        }
        newEl.addEventListener('transitionend', finish)
        setTimeout(finish, 400)
      })
    })
  }

  function scheduleSave() {
    if (saveTimer) clearTimeout(saveTimer)
    saveTimer = setTimeout(() => {
      localStorage.setItem(posKey(), String(page))
    }, 300)
  }

  function jumpToToc(entry) {
    tocOpen = false
    const idx = pages.findIndex((p) => p.contains(entry.el))
    if (idx >= 0) showPage(idx)
  }

  function onWheel(e) {
    const cur = pages[page]
    if (cur && cur.style.overflowY === 'auto') return
    e.preventDefault()
    const now = Date.now()
    if (now - lastWheel < 250) return
    const d = Math.abs(e.deltaX) > Math.abs(e.deltaY) ? e.deltaX : e.deltaY
    if (d > 20) {
      lastWheel = now
      showPage(page + 1)
    } else if (d < -20) {
      lastWheel = now
      showPage(page - 1)
    }
  }

  function onKeydown(e) {
    if (tocOpen && e.key === 'Escape') {
      tocOpen = false
      return
    }
    switch (e.key) {
      case 'ArrowRight':
      case 'PageDown':
      case ' ':
        e.preventDefault()
        showPage(page + 1)
        break
      case 'ArrowLeft':
      case 'PageUp':
        e.preventDefault()
        showPage(page - 1)
        break
      case 'Home':
        e.preventDefault()
        showPage(0)
        break
      case 'End':
        e.preventDefault()
        showPage(pages.length - 1)
        break
    }
  }

  function changeFont(d) {
    fontPx = Math.min(30, Math.max(12, fontPx + d))
    localStorage.setItem('readfont', String(fontPx))
    if (mountEl) mountEl.style.fontSize = fontPx + 'px'
    const ratio = pages.length > 1 ? page / (pages.length - 1) : 0
    buildPages()
    showPage(Math.round(ratio * Math.max(0, pages.length - 1)))
  }

  function onResize() {
    if (state !== 'ready' || !mountEl) return
    const ratio = pages.length > 1 ? page / (pages.length - 1) : 0
    buildPages()
    showPage(Math.round(ratio * Math.max(0, pages.length - 1)))
  }

  $effect(() => {
    load()
    const onR = () => {
      clearTimeout(resizeTimer)
      resizeTimer = setTimeout(onResize, 250)
    }
    window.addEventListener('resize', onR)
    window.addEventListener('keydown', onKeydown)
    return () => {
      loadToken++
      clearTimeout(resizeTimer)
      window.removeEventListener('resize', onR)
      window.removeEventListener('keydown', onKeydown)
      document.getElementById('fb2view-style')?.remove()
    }
  })

  $effect(() => {
    if (state !== 'ready') return
    const raf = requestAnimationFrame(() => {
      if (mountEl) {
        mountEl.style.fontSize = fontPx + 'px'
        buildPages()
        const saved = clampPage(Number(localStorage.getItem(posKey())) || 0)
        showPage(saved, false)
      }
    })
    return () => cancelAnimationFrame(raf)
  })
</script>

<svelte:head>
  <title>{title ? title + ' — Читалка' : 'Читалка'}</title>
</svelte:head>

<div class="reader">
  <div class="topbar">
    <button class="icon" title="Назад к книге" onclick={() => navigate(`/book/${uid}`)}>←</button>
    <div class="rtitle">{title || 'Читалка'}</div>
    {#if toc.length > 1}
      <button class="icon" title="Оглавление" onclick={() => (tocOpen = !tocOpen)}>☰</button>
    {/if}
    <button class="icon" title="Меньше шрифт" onclick={() => changeFont(-1)}>A−</button>
    <button class="icon" title="Больше шрифт" onclick={() => changeFont(1)}>A+</button>
    <div class="pagenum">{page + 1} / {pages.length || 1}</div>
  </div>

  {#if state === 'loading'}
    <div class="center muted">Загрузка…</div>
  {:else if state === 'error'}
    <div class="center">
      <p>{error}</p>
      <p>
        <a href="/login">Войти</a> · <a href={`/book/${uid}`}>К книге</a>
      </p>
    </div>
  {:else}
    <div class="viewportbind r-scope" bind:this={mountEl} onwheel={onWheel}></div>
    <div class="progress">
      <div class="pfill" style="width: {pages.length ? ((page + 1) / pages.length) * 100 : 0}%"></div>
    </div>
    <div class="navbtns">
      <button disabled={page === 0} onclick={() => showPage(page - 1)} title="Назад (←)">‹</button>
      <span>
        {page + 1} / {pages.length || 1} ·
        {pages.length > 1 ? ((page / (pages.length - 1)) * 100) | 0 : 0}%
      </span>
      <button disabled={page >= pages.length - 1} onclick={() => showPage(page + 1)} title="Вперёд (→)">›</button>
    </div>
  {/if}

  {#if tocOpen && toc.length}
    <div class="tocpanel" onclick={() => (tocOpen = false)}>
      <div class="tocinner" onclick={(e) => e.stopPropagation()}>
        <h3>Содержание</h3>
        <ul>
          {#each toc as t (t)}
            <li class:deep={t.depth > 0}>
              <button onclick={() => jumpToToc(t)}>{t.text}</button>
            </li>
          {/each}
        </ul>
      </div>
    </div>
  {/if}
</div>

<style>
  .reader {
    position: fixed;
    inset: 0;
    z-index: 50;
    display: flex;
    flex-direction: column;
    height: 100dvh;
    background: var(--bg);
  }
  .topbar {
    display: flex;
    align-items: center;
    gap: 0.4rem;
    padding: 0.4rem 0.7rem;
    background: var(--bg-soft);
    border-bottom: 1px solid var(--border-soft);
    flex-shrink: 0;
  }
  .rtitle {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-weight: 600;
    font-size: 0.95rem;
  }
  .icon {
    background: var(--card);
    border: 1px solid var(--border);
    color: var(--fg);
    border-radius: 6px;
    padding: 0.2rem 0.55rem;
    cursor: pointer;
    font: inherit;
    font-size: 0.9rem;
  }
  .icon:hover {
    border-color: var(--accent);
    color: var(--accent);
  }
  .pagenum {
    color: var(--muted);
    font-size: 0.85rem;
    min-width: 5.5em;
    text-align: right;
  }
  .center {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
  }
  .viewportbind {
    position: relative;
    flex: 1;
    min-height: 0;
    overflow: hidden;
    background: var(--bg);
  }
  .progress {
    height: 4px;
    background: var(--border-soft);
    flex-shrink: 0;
  }
  .pfill {
    height: 100%;
    background: var(--accent);
    transition: width 0.15s ease;
  }
  .navbtns {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 1rem;
    padding: 0.35rem;
    background: var(--bg-soft);
    border-top: 1px solid var(--border-soft);
    flex-shrink: 0;
    color: var(--muted);
    font-size: 0.85rem;
  }
  .navbtns button {
    background: var(--card);
    border: 1px solid var(--border);
    color: var(--fg);
    border-radius: 6px;
    width: 2.2rem;
    height: 1.8rem;
    font-size: 1.1rem;
    cursor: pointer;
    line-height: 1;
  }
  .navbtns button:disabled {
    opacity: 0.35;
    cursor: default;
  }
  .navbtns button:not(:disabled):hover {
    border-color: var(--accent);
    color: var(--accent);
  }
  .tocpanel {
    position: absolute;
    inset: 0;
    background: rgb(0 0 0 / 0.45);
    z-index: 20;
    display: flex;
    justify-content: flex-end;
  }
  .tocinner {
    width: min(320px, 85%);
    background: var(--card);
    border-left: 1px solid var(--border);
    padding: 1rem;
    overflow-y: auto;
  }
  .tocinner h3 {
    margin-top: 0;
  }
  .tocinner ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .tocinner li.deep button {
    padding-left: 1.6rem;
    color: var(--muted);
  }
  .tocinner li button {
    display: block;
    width: 100%;
    text-align: left;
    background: none;
    border: none;
    color: var(--fg);
    padding: 0.35rem 0.4rem;
    cursor: pointer;
    border-radius: 6px;
    font: inherit;
    font-size: 0.9rem;
  }
  .tocinner li button:hover {
    background: var(--card-hover);
    color: var(--accent);
  }
  :global(.rpage) {
    height: 100%;
    box-sizing: border-box;
    overflow: hidden;
    padding: 1.1em 1.4em;
  }
  :global(.rpage img) {
    max-width: 100%;
    height: auto;
    max-height: calc(100dvh - 230px);
  }
  :global(.rpage table) {
    max-width: 100%;
  }
</style>