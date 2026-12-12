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
  await api.login({ username, password })
  await refreshSession()
}

export async function logout() {
  try {
    await api.logout()
  } catch {}
  session.set(anonymous)
}

refreshSession()