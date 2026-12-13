import { writable } from 'svelte/store'
import { api } from './api.js'

const anonymous = { authenticated: false, username: '', is_admin: false }

export const session = writable(anonymous)

export async function refreshSession() {
  try {
    session.set(await api.session())
  } catch {
    session.set(anonymous)
  }
}

export async function login(username, password) {
  const d = await api.login({ username, password })
  if (!d || !d.username) {
    throw new Error('Сервер не подтвердил вход — обновите страницу')
  }
  session.set({ authenticated: true, username: d.username, is_admin: !!d.is_admin })
}

export async function logout() {
  try {
    await api.logout()
  } catch {}
  session.set(anonymous)
}

refreshSession()