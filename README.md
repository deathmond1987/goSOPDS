# goSOPDS

OPDS-каталог библиотеки электронных книг. Один Go-бинарь со встроенным хранилищем bbolt — без внешних БД и зависимостей.

Возможности:

- сканирование библиотеки (FB2/EPUB/PDF/DJVU, включая INPX), веб-каталог с поиском, авторами, сериями, жанрами и обложками;
- OPDS 2-фиды для читалок (Moon+ Reader и другие), Basic Auth, полки;
- выдача книг и конвертация FB2 в EPUB 2 / EPUB 3 / KFX на лету — конвертер fb2cng вшит в бинарь, настройка не нужна;
- Telegram-бот: поиск книг и выдача в личку, кликабельные серии, пагинация,
  динамический лимит аннотаций под бюджет сообщения Telegram (4096 кодовых точек);
- torrent-синхронизация библиотеки (дельта-докачка по хэшам);
- админка на `/admin`: настройки, пользователи, каталог, редактирование книг.

## Быстрый старт

`docker-compose.yml`:

```yaml
services:
  gosopds:
    build: .
    ports:
      - "8080:8080"
    environment:
      GOSOPDS_ADMIN_USER: admin
      GOSOPDS_ADMIN_PASS: change-me
      GOSOPDS_ROOT_LIB: /library
    volumes:
      - gosopds-data:/data
      - /path/to/library:/library
    restart: unless-stopped

volumes:
  gosopds-data:
```

`docker compose up -d --build`

Обязательные переменные: `GOSOPDS_ADMIN_USER`/`GOSOPDS_ADMIN_PASS` — учётка админки (иначе `/admin` недоступен), `GOSOPDS_ROOT_LIB` — корень библиотеки в контейнере (default `/library`). Остальные настройки — в админке `http://localhost:8080/admin`. При первом старте запускается скан библиотеки, затем каталог доступен на `http://localhost:8080/`.

## Сборка из исходников

Go 1.27+ и Node 20+ (SPA):

```bash
npm ci --prefix web && npm run build --prefix web
CGO_ENABLED=0 go build -o gosopds ./cmd/gosopds
./gosopds serve
```

`docker build` собирает SPA и встраивает её в бинарь автоматически.

### Кеш Go-зависимостей в CI

Джоба `deps` forgejo-воркфлоу релиза собирает образ `gosopds-deps:deps-<hash>`
(`golang:1.27-alpine` с прогретым модульным кэшем от `go mod download`). Хеш —
sha256 (12 hex) от `go.mod`, `go.sum`, `third_party/fb2cng/go.mod` и
`Dockerfile.deps`; если тег уже есть в реестре, сборка пропускается. Стадия
`build` в `Dockerfile` стартует с этого образа через `--build-arg DEPS_IMAGE`
(дефолт `golang:1.27-alpine` — фолбэк для GitHub-зеркала и локальных сборок),
поэтому релизный docker-джоб не тратит ~40 с на повторный `go mod download`.
На содержимое бинарника кеш не влияет: `go build` верифицирует модули по
`go.sum`, а слои `docker build` кешируются по содержимому.

## Образ и бинарники

При пуше тега `v*` GitHub Actions прогоняет тесты и публикует:

- docker-образ `ghcr.io/deathmond1987/gosopds` (linux/amd64, linux/arm64; теги `latest`, `X.Y.Z`, `X.Y`, `X`):

  ```bash
  docker pull ghcr.io/deathmond1987/gosopds:latest
  ```

- stripped-бинарники в Releases: `gosopds-linux-{amd64,arm64,armv7}.tar.gz` и `sha256sums.txt` (armv7 — 32-битный ARM, GOARM=7).

Релиз: `git tag v1.2.3 && git push origin v1.2.3` — версия бинарника и образа проставляется из тега.

## Документация

- `README.md` — быстрый старт, сборка из исходников, образы и бинарники;
- `BUGS.md` — аудит текущего кода и тестовое покрытие;
- `plan.md` — трекер задач развития;
- `TELEGRAM_BOT_DEBUG.md` — отладка Telegram-бота: локальный Bot API server,
  эмпирические лимиты Telegram, динамический лимит аннотаций под бюджет
  сообщения, кликабельные серии, регрессионные тесты.
