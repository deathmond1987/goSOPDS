import { writable } from 'svelte/store'

function parse() {
  const path = location.pathname || '/'
  const query = Object.fromEntries(new URLSearchParams(location.search))
  return { path, query }
}

export const route = writable(parse())

export function navigate(to) {
  history.pushState({}, '', to)
  route.set(parse())
  window.scrollTo(0, 0)
}

window.addEventListener('popstate', () => {
  route.set(parse())
  window.scrollTo(0, 0)
})
