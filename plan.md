# Plan goSOPDS

Трекёр задач: выполняем шаги по порядку, отмечаем выполненные `[x]` с доказательством.
После проверки каждого шага — коммит с описанием.

## 1. CI/CD — [x] выполнено (проверено 2026-12-12)

- [x] CI workflow: gofmt/vet/test на push в main и PR (`.github/workflows/ci.yml`)
- [x] Починен энвайромент-зависимый тест `TestAPIClientSocks5Variants` (в CI `localhost` → `::1`)
- [x] Release workflow по тегу `v*`: GHCR-образ (linux/amd64, linux/arm64) + stripped-бинарники amd64/arm64/armv7 (`.github/workflows/release.yml`)
- [x] Инъекция версии из тега: `-X main.version` в бинарник, `ARG VERSION` в Dockerfile
- [x] Тег `v0.2.0` → GitHub Release: `gosopds-linux-{amd64,arm64,armv7}.tar.gz` + `sha256sums.txt`
- [x] Образ `ghcr.io/deathmond1987/gosopds` публичный, multi-arch

Доказательства: run 48995558976 — success (test/binaries/release/docker);
`docker buildx imagetools inspect ghcr.io/deathmond1987/gosopds:0.2.0` — linux/amd64 + linux/arm64;
Release v0.2.0 — 4 файла.

## 2. Дизайн SPA-страниц — [x] выполнено (проверено 2026-12-12)

Цель: более красивый, современный web-каталог.

- [x] 2.1 Гайды по дизайну изучены: Refactoring UI (тени вместо лишних рамок, type scale, spacing-система, двухчастные тени, accent-цвет), web.dev (skeleton-загрузки против CLS, focus-visible)
- [x] 2.2 Аудит `web/src`: 66-строчный app.css, глобальные стили, e2e-селекторы (.book/.title/.sub/.error/.badge/table.grid/.facets/.current) — сохранены
- [x] 2.3 Дизайн-система в `app.css`: токены тёмной/светлой темы (`[data-theme]`), типографика, spacing, тени `--shadow/--shadow-lg`, радиусы, transition; анти-FOUC скрипт темы в `index.html`
- [x] 2.4 Редизайн страниц: hero на Home + stat-карточки, dirlist→плитки (Catalog/Genres), карточка книги с крупной обложкой и pill-кнопками (Book), sticky-шапка с blur и active-подсветкой (Menu), скелетоны загрузки, footer
- [x] 2.5 Адаптивность (media 640px) + переключатель тёмной/светлой темы (localStorage, prefers-color-scheme)
- [x] 2.6 Проверка: `npm run build` OK; UI E2E 33/33 (попутно починен устаревший тест admin.spec: ключ `GOSOPDS_TELEBOT_PROXY` → `GOSOPDS_PROXY`); corpus E2E 186/186
- [x] 2.7 Коммит с описанием

## 3. Следжение за обновлением раздачи rutracker — [x] предложено (2026-12-12), реализация не начата

Тема: https://rutracker.org/forum/viewtopic.php?t=5462398

- [x] 3.1 Механика изучена: без авторизации rutracker отдаёт 403 (бот-защита); кука `bb_data` — HttpOnly, cross-origin из браузера не читается → только ручной ввод или логин бэкендом. Обновления раздачи — правка первого поста (новый magnet/info-hash при смене файлов) и/или новые сообщения в теме
- [x] 3.2 Архитектура предложена (ниже)
- [ ] 3.3 Реализация: бэкенд-поллер + настройки в админке + интеграция с `internal/torrent`
- [ ] 3.4 Тесты (юнит на парсинг + e2e с заглушкой HTML)

### Предложенная архитектура (3.2)

**Новые настройки** (реестр `internal/web/admin_settings.go`, аналогно torrent-ключам):
- `GOSOPDS_RUTRACKER_ENABLE` (bool, false) — фоновый опрос
- `GOSOPDS_RUTRACKER_URL` (string) — URL темы или id (`5462398`); нормализация на бэкенде
- `GOSOPDS_RUTRACKER_COOKIE` (string, Secret) — значение `bb_data` из браузера после логина
- `GOSOPDS_RUTRACKER_INTERVAL` (int, 300с, мин 60) — период опроса
- `GOSOPDS_RUTRACKER_AUTOAPPLY` (bool, true) — автоматически применять новый magnet в `GOSOPDS_TORRENT_MAGNET`

**Бэкенд** (`internal/rutracker` или модуль в `internal/torrent`):
1. Тикер: GET `viewtopic.php?t=<id>` с заголовком `Cookie: bb_data=<cookie>` (и `GOSOPDS_PROXY` при необходимости)
2. Парсинг: все `magnet:\?xt=urn:btih:<hex40|base32>` из HTML (первый пост + последние сообщения), HTML-декодирование сущностей; извлечение info-hash; выбор «актуального» — последний по порядку в теме (или по дате правки первого поста)
3. Дедупликация: сравнение info-hash с текущим `GOSOPDS_TORRENT_MAGNET` / state движка (`stateDoc.InfoHash`); при совпадении — noop
4. При изменении: если AUTOAPPLY — PUT `GOSOPDS_TORRENT_MAGNET` (тот же путь, что админка) → движок сам выполнит верификацию и дельта-докачку недостающих файлов (`internal/torrent` engine: verify → fetch → place, `pruneTracked` уберёт пропавшие); иначе — только статус «обнаружено обновление» в админке + кнопка «Применить»
5. Ошибки (403/кука протухла/сеть) — статус в админке, повтор по интервалу; 403 → явное сообщение «кука устарела, обновите bb_data»

**Админка** (вкладка Torrent):
- Секция «Слежение за rutracker»: URL темы, поле cookie + кнопка «Открыть rutracker» (новая вкладка на `login.php` — пользователь логинится, копирует `bb_data` из DevTools → Application → Cookies и вставляет; автоматически «взять» HttpOnly-куку нельзя), интервал, AUTOAPPLY, статус поллера (последняя проверка, найденный info-hash, ошибка), кнопка «Проверить сейчас»

**Опционально (v2)**: автообновление куки — бэкенд хранит логин/пароль rutracker и сам делает POST `login.php`, обновляя `bb_data`; риск: капча/блокировки. Рекомендую начать с ручного ввода cookie.

**Тесты**: юнит — парсинг magnet из HTML-фикстур (первый пост, несколько magnet, base32/hex, HTML-сущности, 403); e2e — поллер с HTTP-заглушкой rutracker, проверка применения magnet и статуса в админке.

---

## Журнал

- 2026-12-12: Шаг 1 выполнен и проверен (CI зелёный, релиз v0.2.0 опубликован, образ в GHCR). Приступа к шагу 2.
- 2026-12-12: Шаг 2 выполнен: дизайн-система (тёмная+светлая темы), редизайн всех страниц, переключатель темы; UI E2E 33/33, corpus E2E 186/186. По пути исправлен устаревший e2e-тест (GOSOPDS_PROXY).
- 2026-12-12: Шаг 3: изучена механика rutracker (403 без куки, bb_data HttpOnly) и зафиксирована архитектура слежения (поллер темы → magnet/info-hash → дедупликация → GOSOPDS_TORRENT_MAGNET → дельта-докачка движком). Ожидает решения пользователя о реализации.
