package bot

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/covers"
	"gosopds/internal/store"
)

var errStop = errors.New("stop")

const accessDeniedText = "❌ У вас нет доступа к этому боту."

type Bot struct {
	st            *store.Store
	cv            *covers.Cache
	cfg           config.Config
	cache         queryCache
	perf          *perfCounters
	fm            *formatter
	api           *apiClient
	token         string
	apiBase       string
	proxy         string
	meDone        bool
	idleReason    string
	openBotWarned bool
	mu            sync.Mutex
	offset        int
	offsetLoaded  bool
	processing    map[string]bool
}

func New(st *store.Store, cv *covers.Cache, cfg config.Config) *Bot {
	return &Bot{
		st:         st,
		cv:         cv,
		cfg:        cfg,
		perf:       newPerfCounters(),
		fm:         newFormatter(defaultBooksPerPage, defaultMaxAnnotation),
		processing: map[string]bool{},
	}
}

func Run(ctx context.Context, args []string) error {
	cfg := config.Load()
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()
	cv := covers.NewCache(st, cfg)
	b := New(st, cv, cfg)
	return b.Poll(ctx)
}

func Start(ctx context.Context, st *store.Store, cv *covers.Cache, cfg config.Config) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				log.Printf("gosopds: telebot crashed: %v", r)
			}
		}()
		if err := New(st, cv, cfg).Poll(ctx); err != nil {
			log.Printf("gosopds: telebot stopped: %v", err)
		}
	}()
	return done
}

var botIdleInterval = 30 * time.Second

func (b *Bot) idle(ctx context.Context, reason string) error {
	if b.idleReason != reason {
		b.idleReason = reason
		log.Printf("gosopds: telebot idle: %s", reason)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(botIdleInterval):
		return nil
	}
}

func (b *Bot) warnOpenBot(bs botSettings) {
	if len(bs.allowedUsers) > 0 || b.openBotWarned {
		return
	}
	b.openBotWarned = true
	log.Printf("gosopds: telebot warning: GOSOPDS_TELEBOT_ALLOWED_USERS is empty, the bot is open to everyone")
}

func (b *Bot) Poll(ctx context.Context) error {
	b.initOffset()
	for {
		if ctx.Err() != nil {
			return nil
		}
		bs := loadBotSettings(b.st, b.cfg).clampDefaults()
		switch {
		case !bs.enabled:
			if err := b.idle(ctx, "disabled by GOSOPDS_TELEBOT_ENABLE"); err != nil {
				return nil
			}
			continue
		case bs.token == "":
			if err := b.idle(ctx, "no token: set GOSOPDS_TELEBOT_API_TOKEN in settings or env"); err != nil {
				return nil
			}
			continue
		}
		b.idleReason = ""
		b.warnOpenBot(bs)
		b.syncFormatter(bs)
		if bs.token != b.token || bs.apiBase != b.apiBase || bs.proxy != b.proxy {
			b.token = bs.token
			b.apiBase = bs.apiBase
			b.proxy = bs.proxy
			b.api = newAPIClient(bs.apiBase, bs.token, bs.proxy)
			b.meDone = false
		}
		api := b.api
		if !b.meDone {
			b.meDone = true
			if me, err := api.getMe(); err != nil {
				log.Printf("gosopds: telebot getMe error: %v", err)
			} else {
				log.Printf("gosopds: telebot bot info loaded: @%s", me.Username)
			}
			b.cache.clear()
			b.fm.clearCache()
		}
		offset := b.currentOffset()
		updates, err := api.getUpdates(offset, pollLongTimeout)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			log.Printf("gosopds: telebot getUpdates error: %v", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(5 * time.Second):
				continue
			}
		}
		for _, u := range updates {
			b.setOffset(u.UpdateID + 1)
			b.handleUpdateSafe(ctx, api, bs, u)
		}
		if len(updates) > 0 {
			b.saveOffset()
		}
		if len(updates) == 0 {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(pollInterval):
			}
		}
	}
}

func (b *Bot) currentOffset() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.offset
}

func (b *Bot) setOffset(v int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if v > b.offset {
		b.offset = v
	}
}

func (b *Bot) initOffset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.offsetLoaded {
		return
	}
	b.offsetLoaded = true
	if v := loadUpdateOffset(b.st); v > b.offset {
		b.offset = v
	}
}

func (b *Bot) saveOffset() {
	b.mu.Lock()
	v := b.offset
	b.mu.Unlock()
	if err := saveUpdateOffset(b.st, v); err != nil {
		log.Printf("gosopds: telebot failed to persist update offset: %v", err)
	}
}

func saveUpdateOffset(st *store.Store, offset int) error {
	return st.Update(func(tx *bolt.Tx) error {
		bucket := tx.Bucket([]byte("tgstate"))
		if bucket == nil {
			return nil
		}
		return bucket.Put([]byte("update_offset"), []byte(strconv.Itoa(offset)))
	})
}

func loadUpdateOffset(st *store.Store) int {
	var offset int
	_ = st.View(func(tx *bolt.Tx) error {
		bucket := tx.Bucket([]byte("tgstate"))
		if bucket == nil {
			return nil
		}
		raw := bucket.Get([]byte("update_offset"))
		if len(raw) == 0 {
			return nil
		}
		v, err := strconv.Atoi(string(raw))
		if err != nil {
			return nil
		}
		offset = v
		return nil
	})
	return offset
}

func (b *Bot) syncFormatter(bs botSettings) {
	b.fm.booksPerPage = bs.booksPerPage
	b.fm.maxAnnotation = bs.maxAnnotation
}

func (b *Bot) handleUpdateSafe(ctx context.Context, api *apiClient, bs botSettings, u tgUpdate) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("gosopds: telebot update %d crashed: %v", u.UpdateID, r)
		}
	}()
	b.handleUpdate(ctx, api, bs, u)
}

func (b *Bot) handleUpdate(ctx context.Context, api *apiClient, bs botSettings, u tgUpdate) {
	b.syncFormatter(bs)
	if u.Message != nil {
		chatID := u.Message.Chat.ID
		userID := u.Message.From.ID
		if !bs.allowed(userID) {
			log.Printf("gosopds: telebot denied access for user: %d", userID)
			b.send(api, chatID, accessDeniedText, false, nil)
			return
		}
		recordChat(b.st, chatID, userID)
		text := strings.TrimSpace(u.Message.Text)
		if strings.HasPrefix(text, "/") {
			b.command(api, bs, chatID, userID, text)
			return
		}
		if text != "" {
			b.performSearch(ctx, api, bs, chatID, userID, text, 0)
		}
		return
	}
	if u.CallbackQuery != nil {
		b.handleCallback(ctx, api, bs, u.CallbackQuery)
	}
}

func (b *Bot) command(api *apiClient, bs botSettings, chatID int64, userID int64, text string) {
	switch {
	case strings.Contains(text, "/start"):
		if !bs.allowed(userID) {
			b.send(api, chatID, accessDeniedText, false, nil)
			return
		}
		b.send(api, chatID, welcomeMessage(), false, nil)
	case strings.Contains(text, "/help"):
		if !bs.allowed(userID) {
			b.send(api, chatID, accessDeniedText, false, nil)
			return
		}
		b.send(api, chatID, helpMessage(bs.maxSearchResults), false, nil)
	}
}

func welcomeMessage() string {
	return `
📚 Добро пожаловать в бот поиска книг!

🔍 Как использовать:
• Просто напишите название книги, автора или серии
• Используйте /help для получения справки
• Нажмите на кнопки 📥 для скачивания книг

Примеры:
• "Толстой Война и мир"
• "Достоевский"
• "Властелин колец"
`
}

func helpMessage(maxSearchResults int) string {
	return fmt.Sprintf(`
📖 Справка по использованию бота:

🔍 Поиск книг:
• Напишите название книги: "Война и мир"
• Напишите автора: "Лев Толстой"
• Напишите серию: "Властелин колец"
• Комбинированный поиск: "Толстой Война"

📥 Скачивание:
• После поиска появятся кнопки 📥 рядом с книгами
• Нажмите на кнопку для получения файла

📋 Команды:
/start - Начать работу с ботом
/help - Показать эту справку

💡 Советы:
• Поиск не чувствителен к регистру
• Можно искать по части названия
• Результаты ограничены %d книгами
`, maxSearchResults)
}

func (b *Bot) send(api *apiClient, chatID int64, text string, html bool, buttons [][]inlineButton) int {
	id, err := api.sendMessage(chatID, text, html, buttons)
	if err != nil {
		log.Printf("gosopds: telebot send: %v", err)
	}
	return id
}

func (b *Bot) edit(api *apiClient, chatID int64, messageID int, text string, html bool, buttons [][]inlineButton) {
	if messageID == 0 {
		return
	}
	if err := api.editMessageText(chatID, messageID, text, html, buttons); err != nil {
		log.Printf("gosopds: telebot edit: %v", err)
	}
}

func (b *Bot) beginRequest(chatID int64, query string, page int) bool {
	key := fmt.Sprintf("%d_%s_%d", chatID, query, page)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.processing[key] {
		return false
	}
	b.processing[key] = true
	return true
}

func (b *Bot) endRequest(chatID int64, query string, page int) {
	key := fmt.Sprintf("%d_%s_%d", chatID, query, page)
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.processing, key)
}

func (b *Bot) genres() map[string]string {
	var out map[string]string
	_ = b.st.View(func(tx *bolt.Tx) error {
		out = b.genreMap(tx)
		return nil
	})
	return out
}

func (b *Bot) facets(searchType, variant string, bs botSettings) []facetHit {
	var out []facetHit
	_ = b.st.View(func(tx *bolt.Tx) error {
		out = b.searchByType(tx, searchType, variant, bs)
		return nil
	})
	return out
}

func (b *Bot) performSearch(ctx context.Context, api *apiClient, bs botSettings, chatID, userID int64, query string, page int) {
	start := time.Now()
	if !b.beginRequest(chatID, query, page) {
		b.send(api, chatID, "⏳ Поиск уже выполняется, пожалуйста, подождите...", false, nil)
		return
	}
	defer b.endRequest(chatID, query, page)

	loadingID := b.send(api, chatID, "🔍 Выполняем поиск...", false, nil)

	results, searchType := b.searchAll(query, bs)
	b.perf.recordSearch(time.Since(start), len(generateSearchVariants(query)))

	if len(results) == 0 {
		b.edit(api, chatID, loadingID, fmt.Sprintf("❌ По запросу \"%s\" ничего не найдено.\n\nПопробуйте:\n• Изменить запрос\n• Проверить правописание\n• Использовать более общие слова", query), false, nil)
		return
	}

	var seriesResults []searchResultItem
	for _, r := range results {
		if r.Type == "series" {
			seriesResults = append(seriesResults, r)
		}
	}

	genreMap := b.genres()
	var formatted formattedResult
	var keyboard [][]inlineButton

	if len(seriesResults) > 0 && len(results) == 1 {
		s := seriesResults[0]
		formatted = b.fm.formatSeriesBooks(s.Data, s.Name, page, genreMap)
		keyboard = b.fm.createSeriesBooksKeyboard(s.Data, s.Name, page)
	} else {
		if searchType == "title" && titleBookCount(results) == 1 {
			if uid := singleTitleUID(results); uid != "" {
				b.downloadBook(ctx, api, bs, chatID, uid)
				return
			}
		}
		formatted = b.fm.formatSearchResults(results, searchType, query, page, genreMap)
		keyboard = b.fm.createInlineKeyboard(results, page, query)
	}

	if strings.TrimSpace(formatted.Text) == "" {
		b.edit(api, chatID, loadingID, "❌ Ошибка: пустое сообщение", false, nil)
		return
	}
	b.edit(api, chatID, loadingID, formatted.Text, true, keyboard)
}

func titleBookCount(results []searchResultItem) int {
	count := 0
	for _, r := range results {
		if r.Type == "title" {
			count += len(r.Data)
		}
	}
	return count
}

func singleTitleUID(results []searchResultItem) string {
	for _, r := range results {
		if r.Type == "title" && len(r.Data) == 1 {
			return r.Data[0].UID
		}
	}
	return ""
}

func (b *Bot) handleCallback(ctx context.Context, api *apiClient, bs botSettings, cq *tgCallbackQuery) {
	chatID := cq.Message.Chat.ID
	if !bs.allowed(cq.From.ID) {
		log.Printf("gosopds: telebot denied access for user: %d", cq.From.ID)
		_ = api.answerCallbackQuery(cq.ID, accessDeniedText)
		return
	}
	_ = api.answerCallbackQuery(cq.ID, "⏳ Обрабатываем запрос...")

	data := cq.Data
	switch {
	case strings.HasPrefix(data, "download_"):
		b.downloadBook(ctx, api, bs, chatID, strings.TrimPrefix(data, "download_"))
	case strings.HasPrefix(data, "book_"):
		b.downloadBook(ctx, api, bs, chatID, strings.TrimPrefix(data, "book_"))
	case strings.HasPrefix(data, "page_"), strings.HasPrefix(data, "search_page_"):
		b.pageCallback(api, bs, cq)
	case strings.HasPrefix(data, "show_series_"):
		seriesName := b.fm.seriesNameByHash(strings.TrimPrefix(data, "show_series_"))
		if seriesName == "" {
			log.Printf("gosopds: telebot unknown series callback: %q", data)
			_ = api.answerCallbackQuery(cq.ID, "❌ Серия не найдена.")
			return
		}
		b.showSeriesBooks(ctx, api, bs, chatID, seriesName, 0)
	case strings.HasPrefix(data, "show_author_series_"):
		b.showAuthorSeries(ctx, api, bs, chatID, strings.TrimPrefix(data, "show_author_series_"))
	case strings.HasPrefix(data, "series_page_"):
		b.seriesPageCallback(api, bs, cq)
	default:
		log.Printf("gosopds: telebot unknown callback data: %q", data)
		_ = api.answerCallbackQuery(cq.ID, "❌ Неизвестный тип запроса.")
	}
}

func (b *Bot) pageCallback(api *apiClient, bs botSettings, cq *tgCallbackQuery) {
	data := cq.Data
	parts := strings.Split(data, "_")
	var page int
	var query string
	if strings.HasPrefix(data, "search_page_") {
		if len(parts) < 4 {
			log.Printf("gosopds: telebot invalid page request format: %q", data)
			return
		}
		n, err := strconv.Atoi(parts[2])
		if err != nil {
			log.Printf("gosopds: telebot invalid page request format: %q", data)
			return
		}
		page = n
		query = b.fm.queryByHash(parts[3])
		if query == "" {
			log.Printf("gosopds: telebot query not found for hash: %s", parts[3])
			_ = api.answerCallbackQuery(cq.ID, "❌ Запрос не найден.")
			return
		}
	} else {
		if len(parts) < 3 {
			log.Printf("gosopds: telebot invalid page request format: %q", data)
			return
		}
		n, err := strconv.Atoi(parts[1])
		if err != nil {
			log.Printf("gosopds: telebot invalid page request format: %q", data)
			return
		}
		page = n
		query = strings.Join(parts[2:], "_")
	}
	b.performSearch(context.Background(), api, bs, cq.Message.Chat.ID, cq.From.ID, query, page)
}

func (b *Bot) seriesPageCallback(api *apiClient, bs botSettings, cq *tgCallbackQuery) {
	data := cq.Data
	parts := strings.Split(data, "_")
	if len(parts) < 4 {
		log.Printf("gosopds: telebot invalid series_page request format: %q", data)
		return
	}
	page, err := strconv.Atoi(parts[2])
	if err != nil {
		log.Printf("gosopds: telebot invalid series_page request format: %q", data)
		return
	}
	seriesID := strings.Join(parts[3:], "_")
	seriesName := b.fm.seriesNameByHash(seriesID)
	if seriesName == "" {
		log.Printf("gosopds: telebot series name not found for hash: %s", seriesID)
		_ = api.answerCallbackQuery(cq.ID, "❌ Серия не найдена.")
		return
	}
	b.showSeriesBooks(context.Background(), api, bs, cq.Message.Chat.ID, seriesName, page)
}

func (b *Bot) showSeriesBooks(ctx context.Context, api *apiClient, bs botSettings, chatID int64, seriesName string, page int) {
	loadingID := b.send(api, chatID, "📚 Загружаем книги серии...", false, nil)
	if loadingID == 0 {
		return
	}
	sbs := bs
	sbs.maxSearchResults = 100
	facets := b.facets("series", seriesName, sbs)
	if len(facets) == 0 {
		b.edit(api, chatID, loadingID, fmt.Sprintf("❌ Серия \"%s\" не найдена.", seriesName), false, nil)
		return
	}
	books := b.booksInfo(facets[0].Books)
	if len(books) == 0 {
		b.edit(api, chatID, loadingID, fmt.Sprintf("❌ Книги серии \"%s\" не найдены.", seriesName), false, nil)
		return
	}
	genreMap := b.genres()
	formatted := b.fm.formatSeriesBooks(books, seriesName, page, genreMap)
	keyboard := b.fm.createSeriesBooksKeyboard(books, seriesName, page)
	b.edit(api, chatID, loadingID, formatted.Text, true, keyboard)
}

func (b *Bot) showAuthorSeries(ctx context.Context, api *apiClient, bs botSettings, chatID int64, query string) {
	loadingID := b.send(api, chatID, "📚 Загружаем серии автора...", false, nil)
	if loadingID == 0 {
		return
	}
	sbs := bs
	sbs.maxSearchResults = 100
	facets := b.facets("author", query, sbs)
	if len(facets) == 0 {
		b.edit(api, chatID, loadingID, fmt.Sprintf("❌ Автор \"%s\" не найден.", query), false, nil)
		return
	}
	books := b.booksInfo(facets[0].Books)
	if len(books) == 0 {
		b.edit(api, chatID, loadingID, fmt.Sprintf("❌ Книги автора \"%s\" не найдены.", query), false, nil)
		return
	}
	counts := map[string]int{}
	var names []string
	for _, book := range books {
		name := strings.TrimSpace(book.Series)
		if name == "" || name == book.Title {
			continue
		}
		if _, ok := counts[name]; !ok {
			names = append(names, name)
		}
		counts[name]++
	}
	if len(names) == 0 {
		b.edit(api, chatID, loadingID, fmt.Sprintf("❌ У автора \"%s\" не найдено книг в сериях.", query), false, nil)
		return
	}
	sort.Strings(names)
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("📚 <b>Серии автора \"%s\":</b>\n\n", query))
	var buttons [][]inlineButton
	for i, name := range names {
		sb.WriteString(fmt.Sprintf("%d. 📖 <b>%s</b> (%d книг)\n", i+1, escapeHTML(name), counts[name]))
		buttons = append(buttons, []inlineButton{{
			Text:         "📚 " + truncateText(name, 30),
			CallbackData: "show_series_" + b.fm.seriesHash(name),
		}})
	}
	b.edit(api, chatID, loadingID, sb.String(), true, buttons)
}

func truncateText(text string, maxLength int) string {
	return cutRunes(text, maxLength)
}

func (b *Bot) downloadBook(ctx context.Context, api *apiClient, bs botSettings, chatID int64, uid string) {
	loadingID := b.send(api, chatID, "📥 Подготавливаем файл для отправки...", false, nil)
	if loadingID == 0 {
		return
	}
	bk, found := b.bookByUID(uid)
	if !found {
		b.edit(api, chatID, loadingID, "❌ Ошибка при получении информации о книге: 404 Файл не найден", false, nil)
		return
	}
	if size, serr := covers.SourceSize(bk, b.cfg.RootLib); serr == nil && size > bs.maxFileSize {
		b.edit(api, chatID, loadingID, fmt.Sprintf("❌ Файл слишком большой (%s). Максимальный размер: %s",
			formatFileSize(size), formatFileSize(bs.maxFileSize)), false, nil)
		return
	}
	data, filename, mime, err := b.bookFile(uid)
	if err != nil {
		message := fmt.Sprintf("❌ Ошибка при получении файла: %v", err)
		if strings.Contains(err.Error(), "404") || strings.Contains(err.Error(), "не найден") {
			message = "❌ Файл книги не найден в базе данных.\n\nВозможные причины:\n• Книга была удалена\n• Файл поврежден\n• Ошибка в базе данных"
		}
		b.edit(api, chatID, loadingID, message, false, nil)
		return
	}
	bookMessage := b.createBookInfoMessage(b.bookInfoOf(bk), b.genres())
	_ = api.deleteMessage(chatID, loadingID)

	coverSent := false
	res, err := b.cv.FullCover(ctx, bk.UID)
	switch {
	case err == nil && res != nil && len(res.Orig) > 0:
		if serr := api.sendPhoto(chatID, bookMessage, true, res.OrigMime, res.Orig); serr != nil {
			log.Printf("gosopds: telebot send cover: %v", serr)
			if len(res.Thumb) > 0 {
				if serr2 := api.sendPhoto(chatID, bookMessage, true, "image/jpeg", res.Thumb); serr2 != nil {
					log.Printf("gosopds: telebot send cover thumb: %v", serr2)
				} else {
					coverSent = true
				}
			}
		} else {
			coverSent = true
		}
	case err != nil && !errors.Is(err, covers.ErrNoCover):
		log.Printf("gosopds: telebot cover error for uid %d: %v", bk.UID, err)
	}
	if !coverSent {
		b.send(api, chatID, "🖼️ Обложка не найдена\n\n"+bookMessage, true, nil)
	}
	if err := sendFile(api, bs, chatID, filename, mime, data); err != nil {
		log.Printf("gosopds: telebot send document: %v", err)
		b.send(api, chatID, fmt.Sprintf("❌ Ошибка при отправке файла: %v", err), false, nil)
	}
}

func sendFile(api *apiClient, bs botSettings, chatID int64, filename, mime string, data []byte) error {
	if int64(len(data)) > bs.maxFileSize {
		return fmt.Errorf("Файл слишком большой (%s). Максимальный размер: %s", formatFileSize(int64(len(data))), formatFileSize(bs.maxFileSize))
	}
	return api.sendDocument(chatID, filename, mime, data)
}

func (b *Bot) createBookInfoMessage(info bookInfo, genreMap map[string]string) string {
	var sb strings.Builder
	sb.WriteString("📚 <b>Информация о книге:</b>\n\n")
	if info.Title != "" {
		sb.WriteString(fmt.Sprintf("📖 <b>Название:</b> %s\n", escapeHTML(info.Title)))
	}
	if info.Author != "" {
		sb.WriteString(fmt.Sprintf("✍️ <b>Автор:</b> %s\n", escapeHTML(info.Author)))
	}
	if info.Series != "" {
		sb.WriteString(fmt.Sprintf("📚 <b>Серия:</b> %s\n", escapeHTML(info.Series)))
	}
	language := info.Language
	if language == "" {
		language = info.Lang
	}
	if language != "" {
		f := b.fm
		if formatted := f.formatLanguage(language); formatted != "" {
			sb.WriteString(fmt.Sprintf("🌐 <b>Язык:</b> %s\n", formatted))
		} else {
			sb.WriteString(fmt.Sprintf("🌐 <b>Язык:</b> %s\n", escapeHTML(language)))
		}
	}
	if info.PublicationDate != "" {
		sb.WriteString(fmt.Sprintf("📅 <b>Дата публикации:</b> %s\n", escapeHTML(info.PublicationDate)))
	} else if info.Year != "" {
		sb.WriteString(fmt.Sprintf("📅 <b>Год выпуска:</b> %s\n", escapeHTML(info.Year)))
	}
	if info.Genre != "" {
		f := b.fm
		if formatted := f.formatGenre(info.Genre, genreMap); formatted != "" {
			sb.WriteString(fmt.Sprintf("📂 <b>Жанр:</b> %s\n", formatted))
		} else {
			sb.WriteString(fmt.Sprintf("📂 <b>Жанр:</b> %s\n", escapeHTML(info.Genre)))
		}
	}
	if info.Annotation != "" {
		clean := cleanHTMLTags(info.Annotation)
		sb.WriteString(fmt.Sprintf("\n📝 <b>Описание:</b>\n<i>%s</i>\n", escapeHTML(clean)))
	}
	return sb.String()
}
