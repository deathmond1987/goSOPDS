async function getJSON(path, params, signal) {
  const url = params ? `${path}?${new URLSearchParams(params)}` : path;
  const res = await fetch(url, { signal });
  if (!res.ok) {
    let msg = `HTTP ${res.status}`;
    try {
      const body = await res.json();
      if (body.error) msg = body.error;
    } catch {}
    throw new Error(msg);
  }
  return res.json();
}

async function sendJSON(method, path, body) {
  const res = await fetch(path, {
    method,
    headers: { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  let data = null;
  try {
    data = await res.json();
  } catch {}
  if (!res.ok) {
    throw new Error(data?.error || `HTTP ${res.status}`);
  }
  return data;
}

export const api = {
  info: () => getJSON("/api/info"),
  books: (p) => getJSON("/api/books", p),
  authors: (p) => getJSON("/api/authors", p),
  series: (p) => getJSON("/api/series", p),
  genres: (p) => getJSON("/api/genres", p),
  catalog: (p) => getJSON("/api/catalog", p),
  book: (uid) => getJSON(`/api/book/${uid}`),
  facets: (p) => getJSON("/api/facets", p),
  login: (data) => sendJSON("POST", "/api/login", data),
  logout: () => sendJSON("POST", "/api/logout"),
  session: () => getJSON("/api/session"),
  shelves: () => getJSON("/api/shelves"),
  shelfAdd: (uid) => sendJSON("POST", "/api/shelves", { uid }),
  shelfDel: (uid) => sendJSON("DELETE", `/api/shelves/${uid}`),
  shelfClear: () => sendJSON("POST", "/api/shelves/clear"),
  adminSettings: () => getJSON("/api/admin/settings"),
  adminSaveSetting: (key, value) =>
    sendJSON("PUT", "/api/admin/settings", { key, value }),
  adminResetSetting: (key) =>
    sendJSON("DELETE", `/api/admin/settings?key=${encodeURIComponent(key)}`),
  adminTorrentStatus: () => getJSON("/api/admin/torrent"),
  adminTorrentSync: () => sendJSON("POST", "/api/admin/torrent/sync", {}),
  adminTorrentStop: () => sendJSON("POST", "/api/admin/torrent/stop", {}),
  adminBooktrackerStatus: () => getJSON("/api/admin/booktracker"),
  adminBooktrackerCheck: () => sendJSON("POST", "/api/admin/booktracker/check", {}),
  adminBooktrackerApply: () => sendJSON("POST", "/api/admin/booktracker/apply", {}),
  adminTelegramTest: () => sendJSON("POST", "/api/admin/telegram/test", {}),
  adminBooks: (p, signal) => getJSON("/api/admin/books", p, signal),
  adminBook: (uid) => getJSON(`/api/admin/book/${uid}`),
  adminSaveBook: (uid, data) => sendJSON("PUT", `/api/admin/book/${uid}`, data),
  adminDeleteBook: (uid) => sendJSON("DELETE", `/api/admin/book/${uid}`),
  adminCatalog: () => getJSON("/api/admin/catalog"),
  adminCreateCatalog: (data) => sendJSON("POST", "/api/admin/catalog", data),
  adminDeleteCatalog: (p) =>
    sendJSON("DELETE", `/api/admin/catalog?path=${encodeURIComponent(p)}`),
  adminUsers: () => getJSON("/api/admin/users"),
  adminCreateUser: (data) => sendJSON("POST", "/api/admin/users", data),
  adminSaveUser: (name, data) =>
    sendJSON("PUT", `/api/admin/users/${encodeURIComponent(name)}`, data),
  adminDeleteUser: (name) =>
    sendJSON("DELETE", `/api/admin/users/${encodeURIComponent(name)}`),
};

export const langNames = {
  0: "Все",
  1: "Кириллица",
  2: "Латиница",
  3: "Цифры",
  9: "Другие",
};
