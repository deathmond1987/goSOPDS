# goSOPDS

OPDS-каталог библиотеки FB2/EPUB/MOBI. Один Go-бинарь со встроенным хранилищем bbolt — без внешних БД и зависимостей.

Возможности:

- сканирование библиотеки (FB2/EPUB/MOBI, включая INPX), веб-каталог с поиском, авторами, сериями, жанрами и обложками;
- OPDS 2-фиды для читалок (Moon+ Reader и другие), Basic Auth, полки;
- выдача книг и конвертация в EPUB/MOBI — конвертеры (fb2c/kindlegen) входят в docker-образ и настроены из коробки;
- Telegram-бот: поиск книг и выдача в личку;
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

Обязательные переменные: `GOSOPDS_ADMIN_USER`/`GOSOPDS_ADMIN_PASS` — учётка админки (иначе `/admin` недоступен), `GOSOPDS_ROOT_LIB` — корень библиотеки в контейнере (default `/library`). Остальные настройки — в админке `http://localhost:8080/admin`; конвертеры уже настроены образом. При первом старте запускается скан библиотеки, затем каталог доступен на `http://localhost:8080/`.

## Сборка из исходников

Go 1.27+ и Node 20+ (SPA):

```bash
npm ci --prefix web && npm run build --prefix web
CGO_ENABLED=0 go build -o gosopds ./cmd/gosopds
./gosopds serve
```

`docker build` собирает SPA и встраивает её в бинарь автоматически.

## Образ и бинарники

При пуше тега `v*` GitHub Actions прогоняет тесты и публикует:

- docker-образ `ghcr.io/deathmond1987/gosopds` (linux/amd64, linux/arm64; теги `latest`, `X.Y.Z`, `X.Y`, `X`):

  ```bash
  docker pull ghcr.io/deathmond1987/gosopds:latest
  ```

- stripped-бинарники в Releases: `gosopds-linux-{amd64,arm64,armv7}.tar.gz` и `sha256sums.txt` (armv7 — 32-битный ARM, GOARM=7).

Релиз: `git tag v1.2.3 && git push origin v1.2.3` — версия бинарника и образа проставляется из тега.
