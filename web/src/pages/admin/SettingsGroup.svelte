<script>
  import { api } from '../../api.js'

  let { items, onChanged } = $props()

  let busy = $state(false)
  let msg = $state('')

  async function save(it) {
    if (it.secret && !String(it.value ?? '').trim()) {
      msg = `Значение ${it.key} скрыто: введите новое или нажмите «Сброс»`
      return
    }
    busy = true
    msg = ''
    try {
      await api.adminSaveSetting(it.key, it.value == null ? '' : String(it.value))
      msg = `Сохранено: ${it.key}`
      if (onChanged) await onChanged()
    } catch (e) {
      msg = `Ошибка: ${e.message}`
    } finally {
      busy = false
    }
  }

  async function reset(it) {
    busy = true
    msg = ''
    try {
      await api.adminResetSetting(it.key)
      msg = `Сброшен default: ${it.key}`
      if (onChanged) await onChanged()
    } catch (e) {
      msg = `Ошибка: ${e.message}`
    } finally {
      busy = false
    }
  }
</script>

{#if msg}
  <p class="muted">{msg}</p>
{/if}
<div class="twrap">
<table class="grid">
  <thead>
    <tr>
      <th>Ключ</th>
      <th>Значение</th>
      <th>По умолчанию</th>
      <th></th>
    </tr>
  </thead>
  <tbody>
    {#each items as it (it.key)}
      <tr>
        <td>
          {it.key}
          {#if it.restart}
            <span class="badge" title="Применяется после перезапуска">restart</span>
          {:else if it.live}
            <span class="badge" title="Применяется сразу, без перезапуска">на лету</span>
          {/if}
          <div class="muted small">{it.desc}</div>
        </td>
        <td>
          {#if it.type === 'bool'}
            <select bind:value={it.value} disabled={busy}>
              <option value="true">true</option>
              <option value="false">false</option>
            </select>
          {:else if it.values && it.values.length}
            <select bind:value={it.value} disabled={busy}>
              {#each it.values as v, i (v)}
                <option value={v}>{it.labels && it.labels[i] ? it.labels[i] : v}</option>
              {/each}
            </select>
          {:else if it.type === 'int'}
            <input type="number" bind:value={it.value} disabled={busy} />
          {:else if it.secret}
            <div class="secretcell">
              {#if it.modified}
                <span class="secretset"><span class="secretmask">••••••••</span> задан</span>
              {/if}
              <input
                type="password"
                bind:value={it.value}
                placeholder={it.modified ? 'введите новый, чтобы заменить' : 'не задан'}
                disabled={busy}
              />
            </div>
          {:else}
            <input type="text" bind:value={it.value} disabled={busy} />
          {/if}
        </td>
        <td class="muted">{it.default || '—'}{#if it.modified} <span class="badge">изменено</span>{/if}</td>
        <td>
          <button onclick={() => save(it)} disabled={busy}>Сохранить</button>
          <button onclick={() => reset(it)} disabled={busy} class="ghost">Сброс</button>
        </td>
      </tr>
    {/each}
    </tbody>
</table>
</div>

<style>
  .twrap { overflow-x: auto; }
  table.grid td { overflow-wrap: anywhere; }
  table.grid input[type='text'],
  table.grid input[type='password'],
  table.grid select { width: 100%; min-width: 0; }
  input[type='number'] { width: 6rem; }
  .small { font-size: 0.8rem; }
  button.ghost { background: transparent; color: inherit; }
  .secretset { display: block; margin-bottom: 0.3rem; font-size: 0.85rem; color: var(--muted); }
  .secretmask { letter-spacing: 0.15em; color: var(--fg); }
  .secretcell input::placeholder { opacity: 1; }
</style>