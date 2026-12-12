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

## 3. Следжение за обновлением раздачи rutracker — [ ] не начато

Тема: https://rutracker.org/forum/viewtopic.php?t=5462398

- [ ] 3.1 Изучить тему и механику обновлений (правка первого поста, новые сообщения, RSS/экспорт)
- [ ] 3.2 Предложить архитектуру слежения: периодический опрос, парсинг magnet/info-hash, дедупликация с библиотекой
- [ ] 3.3 Интеграция с `internal/torrent` (дельта-докачка) и настройками в админке
- [ ] 3.4 Зафиксировать предложение в plan.md, коммит

---

## Журнал

- 2026-12-12: Шаг 1 выполнен и проверен (CI зелёный, релиз v0.2.0 опубликован, образ в GHCR). Приступа к шагу 2.
- 2026-12-12: Шаг 2 выполнен: дизайн-система (тёмная+светлая темы), редизайн всех страниц, переключатель темы; UI E2E 33/33, corpus E2E 186/186. По пути исправлен устаревший e2e-тест (GOSOPDS_PROXY).
