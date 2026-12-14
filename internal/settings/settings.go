package settings

import (
	"errors"
	"strconv"
	"strings"

	"gosopds/internal/torrent"
	"gosopds/internal/version"
)

type Def struct {
	Key     string   `json:"key"`
	Default string   `json:"default"`
	Type    string   `json:"type"`
	Desc    string   `json:"desc"`
	Restart bool     `json:"restart"`
	Secret  bool     `json:"secret"`
	Values  []string `json:"values,omitempty"`
}

var Registry = []Def{
	{Key: "GOSOPDS_TITLE", Default: "HomeLib", Type: "string", Desc: "Заголовок UI и OPDS-фидов"},
	{Key: "GOSOPDS_SUBTITLE", Default: "Домашняя библиотека Version " + version.Value + ".", Type: "string", Desc: "Подзаголовок OPDS-фидов"},
	{Key: "GOSOPDS_ICON", Default: "/static/images/favicon.ico", Type: "string", Desc: "Иконка OPDS-фидов"},
	{Key: "GOSOPDS_MAXITEMS", Default: "60", Type: "int", Desc: "Записей на страницу OPDS-фидов"},
	{Key: "GOSOPDS_SPLITITEMS", Default: "300", Type: "int", Desc: "Порог разбиения фасетов OPDS"},
	{Key: "GOSOPDS_DOUBLES_HIDE", Default: "true", Type: "bool", Desc: "Скрывать дубликаты в списках книг"},
	{Key: "GOSOPDS_TITLE_AS_FILENAME", Default: "true", Type: "bool", Desc: "Имя файла при скачивании из заголовка (транслит)"},
	{Key: "GOSOPDS_FB2TOEPUB", Default: "", Type: "string", Desc: "Путь к конвертеру FB2 в EPUB (пусто — выключено)"},
	{Key: "GOSOPDS_FB2TOMOBI", Default: "", Type: "string", Desc: "Путь к конвертеру FB2 в MOBI (пусто — выключено)"},
	{Key: "GOSOPDS_ALPHABET_MENU", Default: "true", Type: "bool", Desc: "Алфавитное меню (скрипты) в OPDS"},
	{Key: "GOSOPDS_AUTH", Default: "true", Type: "bool", Desc: "Аутентификация: Basic Auth для OPDS, bookshelf по сессии"},
	{Key: "GOSOPDS_ROOT_LIB", Default: "/library", Type: "string", Desc: "Корень библиотеки", Restart: true},
	{Key: "GOSOPDS_TEMP_DIR", Default: "", Type: "string", Desc: "Каталог временных файлов (пусто — системный)", Restart: true},
	{Key: "GOSOPDS_BOOK_EXTENSIONS", Default: ".pdf .djvu .fb2 .epub .mobi", Type: "string", Desc: "Книжные расширения", Restart: true},
	{Key: "GOSOPDS_INPX_ENABLE", Default: "true", Type: "bool", Desc: "Импорт INPX", Restart: true},
	{Key: "GOSOPDS_INPX_SKIP_UNCHANGED", Default: "true", Type: "bool", Desc: "Пропускать неизменённые .inpx", Restart: true},
	{Key: "GOSOPDS_INPX_TEST_ZIP", Default: "false", Type: "bool", Desc: "Тест архивов при импорте", Restart: true},
	{Key: "GOSOPDS_INPX_TEST_FILES", Default: "false", Type: "bool", Desc: "Тест файлов при импорте", Restart: true},
	{Key: "GOSOPDS_COVER_CACHE_MB", Default: "512", Type: "int", Desc: "Лимит файлового кэша обложек, МБ", Restart: true},
	{Key: "GOSOPDS_COVER_EXTRACT_CONCURRENCY", Default: "3", Type: "int", Desc: "Параллельное извлечение обложек", Restart: true},
	{Key: "GOSOPDS_SCAN_WORKERS", Default: "0", Type: "int", Desc: "Потоки скана (0 — число CPU)", Restart: true},
	{Key: "GOSOPDS_COVER_THUMB_SIZE", Default: "300", Type: "int", Desc: "Сторона превью обложки, px", Restart: true},
	{Key: "GOSOPDS_COVER_QUALITY", Default: "75", Type: "int", Desc: "Качество JPEG превью (1–100)", Restart: true},
	{Key: "GOSOPDS_SCAN_SCHEDULED", Default: "false", Type: "bool", Desc: "Плановый cron-скан библиотеки (false — скан только на старте, по watch и после torrent-синка)", Restart: true},
	{Key: "GOSOPDS_SCAN_SHED_MIN", Default: "0", Type: "string", Desc: "Cron-минута планового скана", Restart: true},
	{Key: "GOSOPDS_SCAN_SHED_HOUR", Default: "03", Type: "string", Desc: "Cron-час планового скана", Restart: true},
	{Key: "GOSOPDS_SCAN_SHED_DAY", Default: "10", Type: "string", Desc: "Cron-день месяца планового скана", Restart: true},
	{Key: "GOSOPDS_SCAN_SHED_DOW", Default: "*", Type: "string", Desc: "Cron-день недели планового скана", Restart: true},
	{Key: "GOSOPDS_SCAN_START_DIRECTLY", Default: "true", Type: "bool", Desc: "Разовый скан при старте serve", Restart: true},
	{Key: "GOSOPDS_SCAN_WATCH", Default: "true", Type: "bool", Desc: "Фоновый мониторинг новых/изменённых .inpx", Restart: true},
	{Key: "GOSOPDS_SCAN_WATCH_INTERVAL", Default: "60", Type: "int", Desc: "Интервал проверки новых .inpx, секунд (мин 5)", Restart: true},
	{Key: "GOSOPDS_TELEBOT_ENABLE", Default: "true", Type: "bool", Desc: "Запускать Telegram-бота в процессе serve"},
	{Key: "GOSOPDS_TELEBOT_API_TOKEN", Default: "", Type: "string", Secret: true, Desc: "Токен Telegram-бота (пусто — бот ждёт токен и не отвечает)"},
	{Key: "GOSOPDS_TELEBOT_API_BASE", Default: "https://api.telegram.org", Type: "string", Desc: "База Telegram Bot API"},
	{Key: "GOSOPDS_PROXY", Default: "", Type: "string", Desc: "Общий прокси: telegram-бот и торрент (DHT и uTP — только socks5): http://, https://, socks5://, socks5h:// [user:pass@]host[:port]"},
	{Key: "GOSOPDS_TELEBOT_ALLOWED_USERS", Default: "", Type: "string", Desc: "ID пользователей через запятую (пусто — доступ всем)"},
	{Key: "GOSOPDS_TELEBOT_MAXSEARCHRESULTS", Default: "10", Type: "int", Desc: "Книг на тип совпадения в выдаче бота"},
	{Key: "GOSOPDS_TELEBOT_BOOKSPERPAGE", Default: "10", Type: "int", Desc: "Книг на страницу выдачи бота"},
	{Key: "GOSOPDS_TELEBOT_MAXFILESIZE", Default: "52428800", Type: "int", Desc: "Максимальный размер отправляемого файла, байт"},
	{Key: "GOSOPDS_TELEBOT_MAXANNOTATIONLENGTH", Default: "300", Type: "int", Desc: "Длина аннотации в карточке книги бота"},
	{Key: "GOSOPDS_TORRENT_MAGNET", Default: torrent.DefaultMagnet, Type: "string", Desc: "Magnet-ссылка раздачи (по умолчанию — Flibusta на booktracker.org): при сохранении начинаются верификация и докачка недостающего"},
	{Key: "GOSOPDS_TORRENT_TORRENT", Default: "", Type: "string", Desc: "Путь к .torrent-файлу внутри контейнера (альтернатива магниту)"},
	{Key: "GOSOPDS_TORRENT_PRUNE", Default: "true", Type: "bool", Desc: "Удалять из библиотеки файлы, пропавшие из торрента"},
	{Key: "GOSOPDS_TORRENT_SYNC_TIMEOUT", Default: "1800", Type: "int", Desc: "Таймаут одной синхронизации в секундах (0 — без таймаута)"},
	{Key: "GOSOPDS_TORRENT_DIR", Default: "", Type: "string", Desc: "Каталог дельта-загрузки (пусто — <RootLib>/incomplete)"},
	{Key: "GOSOPDS_BOOKTRACKER_ENABLE", Default: "true", Type: "bool", Desc: "Фоновое слежение за темой booktracker.org: при обновлении раздачи magnet меняется автоматически"},
	{Key: "GOSOPDS_BOOKTRACKER_URL", Default: "https://booktracker.org/viewtopic.php?t=46979", Type: "string", Desc: "Ссылка на тему раздачи booktracker.org (можно указать только id темы)"},
	{Key: "GOSOPDS_BOOKTRACKER_INTERVAL", Default: "604800", Type: "int", Desc: "Интервал проверки темы в секундах (минимум 60)"},
	{Key: "GOSOPDS_BOOKTRACKER_AUTOAPPLY", Default: "confirm", Type: "string", Values: []string{"confirm", "true", "false"}, Desc: "Режим применения нового magnet из темы: confirm — уведомление и применение по кнопке «Применить» в админке; true — применить автоматически (после sanity-гейта); false — только уведомление"},
	{Key: "GOSOPDS_BOOKTRACKER_MAX_SIZE_GB", Default: "2048", Type: "int", Desc: "Sanity-гейт: максимальный размер раздачи для применения, ГБ"},
	{Key: "GOSOPDS_BOOKTRACKER_MAX_FILES", Default: "20000", Type: "int", Desc: "Sanity-гейт: максимальное количество файлов в раздаче"},
	{Key: "GOSOPDS_BOOKTRACKER_NOTIFY", Default: "true", Type: "bool", Desc: "Уведомлять в Telegram об обнаружении и применении обновлений раздачи"},
}

func DefByKey(key string) (Def, bool) {
	for _, d := range Registry {
		if d.Key == key {
			return d, true
		}
	}
	return Def{}, false
}

var ErrBadValue = errors.New("invalid value")

func Validate(d Def, value string) (string, error) {
	switch d.Type {
	case "int":
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return "", ErrBadValue
		}
		if d.Key == "GOSOPDS_COVER_QUALITY" && (n < 1 || n > 100) {
			return "", ErrBadValue
		}
		if d.Key == "GOSOPDS_COVER_THUMB_SIZE" && (n < 50 || n > 4000) {
			return "", ErrBadValue
		}
		if d.Key == "GOSOPDS_COVER_CACHE_MB" && n <= 0 {
			return "", ErrBadValue
		}
		if d.Key == "GOSOPDS_COVER_EXTRACT_CONCURRENCY" && n <= 0 {
			return "", ErrBadValue
		}
		if d.Key == "GOSOPDS_SCAN_WATCH_INTERVAL" && n < 5 {
			return "", ErrBadValue
		}
		if (d.Key == "GOSOPDS_MAXITEMS" || d.Key == "GOSOPDS_SPLITITEMS") && n <= 0 {
			return "", ErrBadValue
		}
		if d.Key == "GOSOPDS_BOOKTRACKER_INTERVAL" && n < 60 {
			return "", ErrBadValue
		}
		if (d.Key == "GOSOPDS_BOOKTRACKER_MAX_SIZE_GB" || d.Key == "GOSOPDS_BOOKTRACKER_MAX_FILES") && n < 1 {
			return "", ErrBadValue
		}
		if n < 0 {
			return "", ErrBadValue
		}
		return strconv.Itoa(n), nil
	case "bool":
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "true", "1", "yes", "on":
			return "true", nil
		case "false", "0", "no", "off":
			return "false", nil
		}
		return "", ErrBadValue
	default:
		if len(d.Values) > 0 {
			v := strings.ToLower(strings.TrimSpace(value))
			for _, allowed := range d.Values {
				if v == allowed {
					return allowed, nil
				}
			}
			return "", ErrBadValue
		}
		return value, nil
	}
}
