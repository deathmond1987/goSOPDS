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

## 3. Следжение за обновлением раздачи rutracker — [x] выполнено (2026-12-12)

Тема: https://rutracker.org/forum/viewtopic.php?t=5462398

- [x] 3.1 Механика изучена: без авторизации rutracker отдаёт 403 (бот-защита); кука `bb_data` — HttpOnly, cross-origin из браузера не читается → только ручной ввод или логин бэкендом. Обновления раздачи — правка первого поста (новый magnet/info-hash при смене файлов) и/или новые сообщения в теме
- [x] 3.2 Архитектура предложена (ниже); по решению пользователя реализован вариант «логин+пароль» (бэкенд сам логинится через `login.php` и получает `bb_data`), ручной cookie — как приоритетный override
- [x] 3.3 Реализация: пакет `internal/rutracker` (поллер, парсинг magnet, логин, куки-сессия, прокси `GOSOPDS_PROXY`), 7 ключей `GOSOPDS_RUTRACKER_*` в реестре настроек, API `GET/POST /api/admin/rutracker[/check]`, wiring в `serve.go` (onApply → `torrent.Engine.Resync` → дельта-докачка), секция «Слежение за rutracker» во вкладке Torrent (статус, настройки, «Проверить сейчас», «Открыть rutracker»)
- [x] 3.4 Тесты: юнит `internal/rutracker` (parse: id темы, magnet hex/base32/l.php/сущности/дубликаты, PickLatest; watcher с httptest-заглушкой rutracker: логин, куки, автоприменение, повторный noop, смена magnet, ошибка без авторизации, неверный пароль, AUTOAPPLY=off, нет URL, нет magnet, кламп интервала); fullserver: 50 настроек, rutracker-эндпоинты 401/200. Проверка: `go test ./...` OK, UI E2E 33/33, corpus E2E 186/186

### Предложенная архитектура (3.2)

**Новые настройки** (реестр `internal/web/admin_settings.go`, аналогично torrent-ключам):
- `GOSOPDS_RUTRACKER_ENABLE` (bool, false) — фоновый опрос
- `GOSOPDS_RUTRACKER_URL` (string) — URL темы или id (`5462398`); нормализация на бэкенде
- `GOSOPDS_RUTRACKER_COOKIE` (string, Secret) — значение `bb_data` из браузера после логина (приоритет над логином/паролем)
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

### Реализовано (итог 3.3–3.4)

- `internal/rutracker/rutracker.go` — `Watcher` (Run: тик 30с, интервал из настроек мин 60с; Check: fetch → parse → PickLatest → автоприменение в `GOSOPDS_TORRENT_MAGNET` → onApply), `StatusDoc` для админки, `LoadSettings`
- `internal/rutracker/client.go` — fetch темы с `Cookie: bb_data`, при 403/редиректе на login — автологин POST `login.php` (cookiejar снимает куку из 302), сессия куки кешируется, повтор один
- `internal/rutracker/parse.go` — `parseTopicID` (id или URL), `ExtractMagnets` (прямые magnet, `%3A`-кодированные, через `download/l.php?u=`/`l.php?u=`, HTML-сущности, dedup по info-hash с сохранением последнего вхождения), `ExtractTorrentLinks` (ссылки `dl.php?t=<id>` и `l.php?u=*.torrent`, резолв относительных против URL темы), `PickLatest` (текущий хэш в теме → noop; иначе последний)
- Скачивание .torrent: при обнаружении обновления поллер качает .torrent из темы (`dl.php?t=<id>`, та же авторизация, 403 → повторный вход), валидирует bencode, сохраняет в `<DataDir>/rutracker/<topic>-<hash>.torrent` (старые файлы других хэшей удаляются), пишет путь в `GOSOPDS_TORRENT_TORRENT` (приоритет над магнитом в движке) и магнит в `GOSOPDS_TORRENT_MAGNET`; при недоступности .torrent — fallback на магнит с предупреждением в статусе. Управление: `GOSOPDS_RUTRACKER_TORRENT` (bool, true)
- Уведомления в Telegram: поллер шлёт сообщения о повторном входе (сессия недействительна → вход выполнен/не выполнен; 403 без учётных данных) и об обнаруженном обновлении раздачи (применён .torrent/магнит или автоприменение выключено). Механизм: `bot.Notify(st, cfg, text)` — токен из настроек, адресаты = `GOSOPDS_TELEBOT_ALLOWED_USERS`, иначе чаты, записанные ботом в бакет `tgchats` при получении обновлений (`recordChat` в handleUpdate). Управление: `GOSOPDS_RUTRACKER_NOTIFY` (bool, true); в serve.go — `rtWatcher.SetNotifier` → `bot.Notify` в горутине
- `internal/rutracker/proxy.go` — `GOSOPDS_PROXY` (http/https/socks5) как у бота
- Ключи: `GOSOPDS_RUTRACKER_ENABLE/_URL/_USERNAME/_PASSWORD(Secret)/_COOKIE(Secret)/_INTERVAL/_AUTOAPPLY`; валидация интервала мин 60
- API: `GET /api/admin/rutracker` (статус), `POST /api/admin/rutracker/check` (немедленная проверка); routes в `web.go`, wiring в `serve.go` (onApply → `trEngine.Resync`)
- UI: вкладка Torrent — карточка «Слежение за rutracker» (статус поллера, таблица настроек, «Проверить сейчас», «Открыть rutracker»); ключи RUTRACKER скрыты с вкладки «Настройки»

**Тесты**: юнит — парсинг magnet из HTML-фикстур (первый пост, несколько magnet, base32/hex, HTML-сущности, 403); e2e — поллер с HTTP-заглушкой rutracker, проверка применения magnet и статуса в админке.

---

## Журнал

- 2026-12-12: Шаг 1 выполнен и проверен (CI зелёный, релиз v0.2.0 опубликован, образ в GHCR). Приступа к шагу 2.
- 2026-12-12: Шаг 2 выполнен: дизайн-система (тёмная+светлая темы), редизайн всех страниц, переключатель темы; UI E2E 33/33, corpus E2E 186/186. По пути исправлен устаревший e2e-тест (GOSOPDS_PROXY).
- 2026-12-12: Шаг 3: изучена механика rutracker (403 без куки, bb_data HttpOnly) и зафиксирована архитектура слежения (поллер темы → magnet/info-hash → дедупликация → GOSOPDS_TORRENT_MAGNET → дельта-докачка движком). Ожидает решения пользователя о реализации.
- 2026-12-12: Шаг 3 выполнен (вариант логин+пароль по выбору пользователя): пакет internal/rutracker (поллер, парсинг magnet, автологин login.php, куки-сессия, прокси), 7 настроек GOSOPDS_RUTRACKER_*, API /api/admin/rutracker[/check], секция в админке, юнит+httptest тесты; go test ./... OK, UI E2E 33/33, corpus E2E 186/186.
- 2026-12-12: Шаг 3 дополнен: скачивание .torrent из темы тем же способом (ExtractTorrentLinks, fetchFile с релогину при 403, bencode-валидация, <DataDir>/rutracker/<topic>-<hash>.torrent, GOSOPDS_TORRENT_TORRENT + fallback на магнит с предупреждением, настройка GOSOPDS_RUTRACKER_TORRENT); тесты parse/watcher, go test OK, UI E2E 33/33, corpus E2E 186/186.
- 2026-12-12: Telegram-уведомления rutracker-поллера: bot.Notify (адресаты — ALLOWED_USERS или бакет tgchats, заполняемый recordChat при обновлениях бота), события: повторный вход (выполнен/не выполнен/нужны учётные данные) и обнаружение обновления раздачи (применён .torrent/магнит, автоприменение выключено); настройка GOSOPDS_RUTRACKER_NOTIFY (всего 52), wiring через SetNotifier в serve.go; тесты bot/notify + 6 rutracker notify-тестов, go test OK, UI E2E 33/33, corpus E2E 186/186.
- 2026-12-13: Удалена функциональность скачивания с rutracker: пакет internal/rutracker, handler /api/admin/rutracker, 9 ключей GOSOPDS_RUTRACKER_*, секция «Слежение за rutracker» в админке; сохранена раздача через magnet/torrent (GOSOPDS_TORRENT_MAGNET/_TORRENT, вкладка Torrent) и общая инфраструктура bot.Notify/recordChat; настройки 43.
- 2026-12-13: Дефолтный magnet — раздача Flibusta на booktracker.org (t=46979, infohash 3e97813a45bf53c8dbd174e51937de5a62569797): torrent.DefaultMagnet + SeedDefaultMagnet (при старте, если ключ не задан; seed пропускается при явно заданном GOSOPDS_TORRENT_MAGNET в env, включая пустое — так E2E-скрипты отключают автосинхронизацию). Новый пакет internal/booktracker — поллер темы (booktracker.org отдаётся без Cloudflare-защиты, .torrent-файлы только после регистрации, поэтому только magnet): тик 30с/интервал из настроек (мин 60с), ExtractMagnets+PickLatest по аналогии с rutracker, при новом info-hash — предупреждение в Telegram + автоприменение magnet в GOSOPDS_TORRENT_MAGNET + trEngine.Resync (дельта-докачка новой версии); GOSOPDS_BOOKTRACKER_ENABLE поддержан в env (override); 5 ключей GOSOPDS_BOOKTRACKER_ENABLE/_URL/_INTERVAL/_AUTOAPPLY/_NOTIFY, API /api/admin/booktracker[/check], карточка «Слежение за booktracker» на вкладке Torrent (настройки 48); тесты parse/watcher (httptest-заглушка)/seed/fullserver, go vet+test OK, UI E2E 33/33 (book.spec.js приведён к WIP-ссылке «Полистать» → /read/{uid}), corpus E2E 186/186.
- 2026-12-13: Прод-деплой: образ sopdsd:latest пересобран (VERSION=v0.2.1, старый сохранён как sopdsd:pre-booktracker), контейнер пересоздан — /mnt/e/fb2 переключён ro→rw (разрешение пользователя: размещение новых файлов при обновлении раздачи), /data-том без изменений. Проверки: healthz/root/api/info 200 (version 0.2.1), скан start_directly added=0/unchanged=599489 за 31с, настройки 48 (booktracker-ключи с дефолтами, ENABLE=true), watcher жив (checks=1, updates=0, current_hash=3e97813a… — уже в теме, noop), torrent state done/last_sync 2026-12-12T23:40 (магнит в БД — rutracker-вариант с тем же infohash, seed пропущен, перепроверки нет), /api/admin/rutracker → 404; в логах ошибок нет. Замечание: GOSOPDS_TELEBOT_API_TOKEN пуст в БД (бот в режиме idle «no token») — было так и до деплоя.
- 2026-12-13: Дефолтный интервал проверки booktracker 300с → 1 неделя (604800с): defaultInterval в internal/booktracker + Default в реестре настроек; тесты на константах, go vet+test (booktracker/web/serve) OK; прод-контейнер пересоздан на новом sopdsd:latest — status: interval_seconds=604800, первый тик сразу (checks=1, updates=0, hash в теме — noop), healthz/login 200.
- 2026-12-13: Прокси — только на вкладке «Прокси»: GOSOPDS_PROXY скрыт из общей «Настроек» (AdminSettings.svelte hidden()), примечание обновлено. Проверка соединения без токена Telegram: bot.CheckConnection при пустом токене пробует базу api.telegram.org тем же клиентом (с прокси), любой HTTP-ответ = успех; ConnectionCheck.Message (новый json-поля); AdminProxy.svelte показывает message; fullserver_test cfg.TelebotAPIBase=http://127.0.0.1:1 (внешней сети в тестах нет); новые internal/bot/check_test.go (4 теста: probe без токена, мёртвый socks5 → ошибка, http-прокси + message, getMe с токеном), go vet+test (bot/serve/web) OK, UI E2E 33/33 (assertion: GOSOPDS_PROXY скрыт в «Настройках»). Прод: образ пересобран, контейнер пересоздан, POST /api/admin/telegram/test без токена → {ok:true, message:"…через прокси проверено"} (прокси в БД задан и работает).
- 2026-12-13: Дедупликация (`GOSOPDS_DOUBLES_HIDE`) починена — раньше флагу соответствовал только «поглощённый» дубль внутри одной страницы, сам OPDS-фид вообще не скрывал дубли и в заголовке всегда писал «doubles show». Новый общий пакет `internal/dedupe`: `Key` (нормализованные title+авторы, пустые авторы отбрасываются) и `Window(books, start, end, overlap)` — порт as-is-алгоритма (`views.py:215-260`, `feeds.py:460-495`): сворачивание подряд идущих дублей, расширение окна на 1 книгу влево при `start>0` с последующим `pop(0)`, «вытягивание» дублей со следующей страницы в счётчик последней карточки. Web (`internal/web/books.go`): для `searchtype=m|b|a|s|g` при непустом terms и включённом флаге `/api/books` считает полный список (`SearchBooks`/`ByAuthor`/`BySeries`/`ByGenre`) и отдаёт уже свёрнутую страницу — дубли больше не появляются на разных страницах; `total` — число доступных книг (как в as-is); `doubles` в ответе — размер группы (как раньше, бейдж SPA `x{b.doubles}`), одиночные книги бейджа не получают. OPDS (`internal/opds`): `feedSettings.doublesHide` читает `GOSOPDS_DOUBLES_HIDE` (default true), `searchBooksFeed` сворачивает дубли в окне пагинатора (`d1FirstPos/d1LastPos` — quirk «страница 2 повторяет последнюю запись» сохранён, `TestSearchPagination` зелёный) и в заголовке честно пишет «doubles hide»/«doubles show». Ограничение (осознанное): browse без terms (`m|b`) остаётся на `Search*Page` + дедуп внутри страницы — материализация 599489 книг на каждый запрос недопустима, кросс-страничный дедуп на границах там не делается. Тесты: `internal/dedupe/dedupe_test.go` (5), web `TestBooksDedupeAcrossPages`, opds `TestSearchBooksDedupe`; gofmt/vet/`go test ./...` OK, corpus E2E 186/186, UI E2E 33/33. Прод: образ `sopdsd:latest` пересобран (откат — `sopdsd:pre-dedupe`), контейнер пересоздан; на реальных данных поиск «Левиафан» total=31 → 29 карточек (две пары свёрнуты, бейджи x2), при limit=1 стр.5 = uid 321308 (x2), стр.6 пуста, повторов uid нет; OPDS-фид 29 entry + «doubles hide», при `GOSOPDS_DOUBLES_HIDE=false` → 31 entry + «doubles show» и все 31 в `/api/books` (потом флаг возвращён в true); healthz 200, скан added=0/unchanged=599489 за 9.5с, в логах ошибок нет. По пути пойман баг первой сборки: бейдж `doubles` проставлялся всем карточкам (=1) — исправлено (`it.Doubles > 0`), регрессия покрыта тестом.
