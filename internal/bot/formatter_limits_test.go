package bot

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"gosopds/internal/covers"
)

// Тесты бюджетов длины сообщений Telegram (лимит 4096 кодовых точек после
// разбора сущностей), динамического лимита аннотаций под бюджет сообщения,
// обрезки страниц, защиты страниц серии и кнопок пагинации.

func countBookMarks(text string) int {
	return strings.Count(text, "📖 <b>")
}

func mustFitTelegram(t *testing.T, text string) {
	t.Helper()
	if n := messageLength(text); n > 4096 {
		t.Fatalf("сообщение длиной %d кодовых точек превышает лимит Telegram 4096", n)
	}
}

// hasCutoff определяет маркер отсечки хвоста страницы — отдельную строку
// «...». Многоточия усечённых аннотаций не путаем: они находятся внутри
// строки книги, а не образуют отдельную строку.
func hasCutoff(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		if line == "..." {
			return true
		}
	}
	return false
}

// messageLength должен считать так же, как Telegram: теги не учитываются,
// сущности декодируются, единица измерения — кодовая точка Unicode.
// Граница 4096 проверена эмпирически на локальном Bot API сервере:
// 4096 эмодзи (8192 единиц UTF-16) проходят, 4097 — ошибка;
// 4096 кириллических символов (8192 байта UTF-8) проходят, 4097 — ошибка.
func TestMessageLengthCountsLikeTelegram(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"", 0},
		{"<b>привет</b>", 6}, // теги не считаются
		{"a &amp; b", 5},     // сущность декодируется в 1 символ
		{"&#039;", 1},        // апостроф из escapeHTML — 1 символ
		{"📖", 1},             // вне-BMP эмодзи — 1 кодовая точка (проверено эмпирически)
		{strings.Repeat("я", 200), 200},
	}
	for _, c := range cases {
		if got := messageLength(c.in); got != c.want {
			t.Errorf("messageLength(%q) = %d, want %d", c.in, got, c.want)
		}
	}
	// Кириллица: 2 байта UTF-8 на символ, 1 кодовая точка — именно поэтому
	// побайтовый подсчёт вдвое урезал бюджет для русских сообщений.
	cyr := strings.Repeat("я", 100)
	if len(cyr) != 200 || messageLength(cyr) != 100 {
		t.Fatal("кириллица должна быть 2 байта UTF-8 / 1 кодовая точка на символ")
	}
}

// Таблица расчёта: длина аннотации → размер строки книги → сколько книг
// помещается на страницу при побайтовой отсечке (старое поведение, бюджет
// 4000 байт) и при подсчёте кодовых точек (4096, как у Telegram).
func TestCharacterBudgetCalculation(t *testing.T) {
	f := newFormatter(30, 300, nil)
	genreMap := map[string]string{"classic": "Русская классика"}
	header := "\n📚 <b>Найденные книги (1-30 из 30):</b>\n\n"
	headerBytes, headerCp := len(header), messageLength(header)

	annLengths := []int{25, 55, 85, 115, 145, 165, 185, 198, 199, 200,
		202, 215, 235, 260, 290, 320, 380, 450, 600, 900}

	t.Logf("%6s | %6s %7s %6s | %12s %10s", "ann", "runes", "bytes", "cp", "bytes<=4000", "cp<=4096")
	for _, n := range annLengths {
		book := bookInfo{
			UID: "1", Title: strings.Repeat("К", 20), Author: strings.Repeat("Ф", 15),
			Ext: "fb2", Size: 204800, Genre: "classic", Year: "2020",
			Annotation: strings.Repeat("я", n),
		}
		line := f.formatBookLine(book, 1, "title", "", genreMap, n)
		lineRunes, lineBytes, lineCp := len([]rune(line)), len(line), messageLength(line)

		// Старое правило: отсечка по байтам UTF-8 против бюджета 4000.
		oldFit, usedBytes := 0, headerBytes
		for i := 0; i < 30; i++ {
			if usedBytes+lineBytes > maxMessageLength {
				break
			}
			usedBytes += lineBytes
			oldFit++
		}
		// Новое правило: кодовые точки против лимита Telegram 4096.
		newFit, usedCp := 0, headerCp
		for i := 0; i < 30; i++ {
			if usedCp+lineCp > 4096 {
				break
			}
			usedCp += lineCp
			newFit++
		}
		t.Logf("%6d | %6d %7d %6d | %12d %10d", n, lineRunes, lineBytes, lineCp, oldFit, newFit)
		if newFit < oldFit {
			t.Fatalf("подсчёт по символам не должен уступать побайтовому (ann=%d)", n)
		}
	}
}

// Полная страница из booksPerPage книг с аннотациями по 200 символов должна
// помещаться в одно сообщение без обрезки (основная цель отладки).
func TestSearchPageFitsFullPageWithLongAnnotations(t *testing.T) {
	f := newFormatter(10, 300, nil)
	genreMap := map[string]string{"classic": "Русская классика"}
	var data []bookInfo
	for i := 1; i <= 15; i++ {
		data = append(data, bookInfo{
			UID: fmt.Sprintf("%020d", i), Title: fmt.Sprintf("Тестовая книга %02d", i),
			Author: "Автор Тестович", Ext: "fb2", Size: 204800, Genre: "classic",
			Year: "2020", Annotation: strings.Repeat("я", 200),
		})
	}
	results := []searchResultItem{{Type: "title", Name: "тестовая", Data: data}}

	res := f.formatSearchResults(results, "title", "тестовая", 0, genreMap)
	if n := countBookMarks(res.Text); n != 10 {
		t.Fatalf("страница должна содержать все 10 книг, получилось %d", n)
	}
	if hasCutoff(res.Text) {
		t.Fatal("полная страница с аннотациями по 200 символов должна помещаться в бюджет")
	}
	mustFitTelegram(t, res.Text)

	last := f.formatSearchResults(results, "title", "тестовая", 1, genreMap)
	if n := countBookMarks(last.Text); n != 5 {
		t.Fatalf("последняя страница должна содержать 5 книг, получилось %d", n)
	}
	mustFitTelegram(t, last.Text)
}

// Длинные заголовки не обрезаются, но страница обязана обрезаться по бюджету
// и остаться в пределах лимита Telegram.
func TestSearchCutoffTriggersOnLongTitles(t *testing.T) {
	f := newFormatter(10, 300, nil)
	var data []bookInfo
	for i := 1; i <= 10; i++ {
		data = append(data, bookInfo{
			UID: fmt.Sprintf("%020d", i), Title: strings.Repeat("Т", 500),
			Author: "Автор Тестович", Ext: "fb2", Size: 204800, Genre: "classic",
			Annotation: strings.Repeat("я", 200),
		})
	}
	results := []searchResultItem{{Type: "title", Name: "т", Data: data}}
	res := f.formatSearchResults(results, "title", "т", 0, nil)
	if !hasCutoff(res.Text) {
		t.Fatal("страница из 10 книг с заголовками по 500 символов должна обрезаться")
	}
	if n := countBookMarks(res.Text); n == 0 || n >= 10 {
		t.Fatalf("ожидалась частичная страница, книг: %d", n)
	}
	mustFitTelegram(t, res.Text)
}

// Страница из 10 книг с тяжёлыми метаданными (длинный заголовок, автор,
// серия, жанры) и длинными аннотациями: аннотации ужимаются под бюджет,
// все книги помещаются в одно сообщение без отсечки хвоста.
func TestSearchAnnotationsShrinkToFitHeavyMetadata(t *testing.T) {
	f := newFormatter(10, 300, nil)
	var data []bookInfo
	for i := 1; i <= 15; i++ {
		data = append(data, bookInfo{
			UID: fmt.Sprintf("%020d", i), Title: strings.Repeat("П", 60) + fmt.Sprintf(" книги %02d", i),
			Author: "Петров Пётр Петрович и соавторы", Series: "Очень Длинная Серия Приключений",
			Genre: "историческая проза, классика", Year: "2024", Size: 15000000, Ext: "fb2",
			Annotation: strings.Repeat("я", 500),
		})
	}
	results := []searchResultItem{{Type: "title", Name: "книги", Data: data}}
	res := f.formatSearchResults(results, "title", "книги", 0, nil)
	if n := countBookMarks(res.Text); n != 10 {
		t.Fatalf("все 10 книг должны поместиться после ужимания аннотаций, получилось %d", n)
	}
	if hasCutoff(res.Text) {
		t.Fatal("сообщение не должно обрезаться — аннотации поджимаются под бюджет")
	}
	if strings.Contains(res.Text, strings.Repeat("я", 500)) {
		t.Fatal("аннотация 500 символов не должна влезать целиком при тяжёлых метаданных")
	}
	if !strings.Contains(res.Text, "...") {
		t.Fatal("усечённые аннотации должны заканчиваться многоточием")
	}
	mustFitTelegram(t, res.Text)
}

// Разреженная страница (мало книг) использует весь бюджет: лимит аннотации
// много больше прежней фиксированной отметки 200, длинная аннотация режется
// только настолько, насколько нужно, чтобы всё влезло.
func TestSearchAnnotationsUseFullBudgetSparsePage(t *testing.T) {
	f := newFormatter(10, 300, nil)
	var data []bookInfo
	for i := 1; i <= 2; i++ {
		data = append(data, bookInfo{
			UID: fmt.Sprintf("%020d", i), Title: fmt.Sprintf("Тестовая книга %02d", i),
			Author: "Автор Тестович", Ext: "fb2", Size: 204800, Genre: "classic",
			Year: "2020", Annotation: strings.Repeat("я", 3000),
		})
	}
	results := []searchResultItem{{Type: "title", Name: "тестовая", Data: data}}
	res := f.formatSearchResults(results, "title", "тестовая", 0, map[string]string{"classic": "Русская классика"})
	if n := countBookMarks(res.Text); n != 2 {
		t.Fatalf("обе книги должны быть на странице, получилось %d", n)
	}
	if hasCutoff(res.Text) {
		t.Fatal("разреженная страница не должна обрезаться")
	}
	if !strings.Contains(res.Text, strings.Repeat("я", 250)) {
		t.Fatal("динамический лимит на разреженной странице должен быть не меньше 250 символов")
	}
	if strings.Contains(res.Text, strings.Repeat("я", 3000)) {
		t.Fatal("аннотация 3000 символов не должна влезать целиком")
	}
	if !strings.Contains(res.Text, "...") {
		t.Fatal("усечённая аннотация должна заканчиваться многоточием")
	}
	mustFitTelegram(t, res.Text)
}

// Страница серии с длинными заголовками: аннотации должны ужиматься под
// бюджет динамически, чтобы все книги страницы поместились в одно сообщение
// (раньше страница просто обрезалась по хвосту книг).
func TestSeriesPageAnnotationsShrinkToFit(t *testing.T) {
	f := newFormatter(10, 300, nil)
	genreMap := map[string]string{"classic": "Русская классика"}

	var long []bookInfo
	for i := 1; i <= 10; i++ {
		long = append(long, bookInfo{
			UID: fmt.Sprintf("%020d", i), Title: strings.Repeat("Т", 150) + fmt.Sprintf(" том %d", i),
			Author: "Автор Тестович", Ext: "fb2", Size: 204800, Genre: "classic",
			Annotation: strings.Repeat("я", 200), Serno: i,
		})
	}
	res := f.formatSeriesBooks(long, "Длинная Серия", 0, genreMap)
	if n := countBookMarks(res.Text); n != 10 {
		t.Fatalf("все 10 книг должны поместиться после ужимания аннотаций, получилось %d:\n%s", n, res.Text)
	}
	if hasCutoff(res.Text) {
		t.Fatalf("страница серии не должна обрезаться — аннотации поджимаются под бюджет:\n%s", res.Text)
	}
	if strings.Contains(res.Text, strings.Repeat("я", 200)) {
		t.Fatal("аннотация по 200 символов не должна влезать целиком при длинных заголовках")
	}
	if !strings.Contains(res.Text, "...") {
		t.Fatal("усечённые аннотации должны заканчиваться многоточием")
	}
	mustFitTelegram(t, res.Text)
}

// Если и строки без аннотаций не помещаются в бюджет (заголовки по 500
// символов), аннотации опускаются полностью, а хвост страницы отсекается
// многоточием «...» — сообщение обязано остаться в пределах лимита Telegram.
func TestSeriesPageLengthGuard(t *testing.T) {
	f := newFormatter(10, 300, nil)
	genreMap := map[string]string{"classic": "Русская классика"}

	var huge []bookInfo
	for i := 1; i <= 10; i++ {
		huge = append(huge, bookInfo{
			UID: fmt.Sprintf("%020d", i), Title: strings.Repeat("Т", 500) + fmt.Sprintf(" том %d", i),
			Author: "Автор Тестович", Ext: "fb2", Size: 204800,
			Annotation: strings.Repeat("я", 200), Serno: i,
		})
	}
	res := f.formatSeriesBooks(huge, "Серия", 0, nil)
	if !hasCutoff(res.Text) {
		t.Fatalf("страница серии обязана обрезаться при превышении бюджета:\n%s", res.Text)
	}
	if strings.Contains(res.Text, "📝") {
		t.Fatal("при нехватке бюджета аннотации должны опускаться полностью")
	}
	mustFitTelegram(t, res.Text)
	if n := countBookMarks(res.Text); n == 0 || n >= 10 {
		t.Fatalf("ожидалась частичная страница серии, книг: %d", n)
	}

	var short []bookInfo
	for i := 1; i <= 10; i++ {
		short = append(short, bookInfo{
			UID: fmt.Sprintf("%020d", i), Title: fmt.Sprintf("Том %02d", i),
			Author: "Автор Тестович", Ext: "fb2", Size: 204800, Genre: "classic",
			Annotation: strings.Repeat("я", 200), Serno: i,
		})
	}
	res = f.formatSeriesBooks(short, "Серия", 0, genreMap)
	if hasCutoff(res.Text) {
		t.Fatal("страница серии с короткими заголовками не должна обрезаться")
	}
	if n := countBookMarks(res.Text); n != 10 {
		t.Fatalf("должны быть показаны все 10 книг, получилось %d", n)
	}
	mustFitTelegram(t, res.Text)
}

// annotationLimitFor: остаток бюджета делится на книги поровну с запасом
// annotationOverhead на каждую; при нехватке — 0 (аннотации опускаются).
func TestAnnotationLimitFor(t *testing.T) {
	cases := []struct {
		name     string
		fixedLen int
		baseLens []int
		want     int
	}{
		{"пустая страница", 100, nil, 0},
		{"типичная страница из 10", 52, []int{149, 149, 149, 149, 149, 149, 149, 149, 149, 149}, 239},
		{"тяжёлые метаданные", 52, []int{216, 216, 216, 216, 216, 216, 216, 216, 216, 216}, 172},
		{"одна книга", 34, []int{149}, 3811},
		{"остаток ноль", 52, []int{1968, 1968}, 0},
		{"не хватает бюджета", 100, []int{3000, 3000}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := annotationLimitFor(c.fixedLen, c.baseLens)
			if got != c.want {
				t.Fatalf("annotationLimitFor(%d, %v) = %d, want %d", c.fixedLen, c.baseLens, got, c.want)
			}
		})
	}
	// Инвариант: лимит × число книг + запас + базы + фикс ≤ бюджета.
	fixed, bases := 52, []int{180, 220, 150, 300, 90, 250, 110, 400, 60, 200}
	limit := annotationLimitFor(fixed, bases)
	total := fixed
	for _, b := range bases {
		total += b + limit + annotationOverhead
	}
	if total > maxMessageLength {
		t.Fatalf("гарантия не выполнена: %d > %d", total, maxMessageLength)
	}
}

// Секции «Найденные серии» и «Серии автора» пишутся в сообщение до книг,
// значит их длина обязана учитываться бюджетом: аннотации ужимаются так,
// чтобы вместе с секциями все книги страницы остались в лимите.
func TestSearchBudgetAccountsForSeriesSections(t *testing.T) {
	f := newFormatter(10, 300, nil)
	genreMap := map[string]string{"classic": "Русская классика"}

	// Реалистичная mixed-выдача: серия «Хроники Отладки» (5 книг) + книги,
	// найденные по заголовку (8 других книг). Всего 13 → страница из 10
	// книг с футером «Страница 1 из 2» и секцией серий сверху.
	var seriesBooks, titleBooks []bookInfo
	for i := 1; i <= 5; i++ {
		seriesBooks = append(seriesBooks, bookInfo{
			UID: fmt.Sprintf("%020d", i), Title: strings.Repeat("Х", 40) + fmt.Sprintf(" том %d", i),
			Author: "Автор Тестович", Series: "Хроники Отладки", Genre: "classic",
			Year: "2020", Size: 204800, Ext: "fb2", Annotation: strings.Repeat("я", 400), Serno: i,
		})
	}
	for i := 6; i <= 13; i++ {
		titleBooks = append(titleBooks, bookInfo{
			UID: fmt.Sprintf("%020d", i), Title: strings.Repeat("Х", 40) + fmt.Sprintf(" книга %d", i),
			Author: "Автор Тестович", Genre: "classic", Year: "2020",
			Size: 204800, Ext: "fb2", Annotation: strings.Repeat("я", 400),
		})
	}
	results := []searchResultItem{
		{Type: "series", Name: "Хроники Отладки", Data: seriesBooks},
		{Type: "title", Name: "хроники", Data: titleBooks},
	}

	res := f.formatSearchResults(results, "mixed", "хроники", 0, genreMap)
	if !strings.Contains(res.Text, "Найденные серии:") || !strings.Contains(res.Text, "Хроники Отладки</b> (5 книг)") {
		t.Fatalf("в выдаче обязана быть секция найденных серий:\n%s", res.Text)
	}
	if n := countBookMarks(res.Text); n != 10 {
		t.Fatalf("страница должна содержать 10 книг, получилось %d", n)
	}
	if !strings.Contains(res.Text, "Страница 1 из 2") {
		t.Fatal("ожидался футер пагинации")
	}
	if hasCutoff(res.Text) {
		t.Fatalf("бюджет учитывает секции серий, отсечка хвоста не нужна:\n%s", res.Text)
	}
	// Аннотации по 400 символов не влезли бы целиком — значит лимит
	// сработал (учли и секции серий, и футер).
	if strings.Contains(res.Text, strings.Repeat("я", 400)) {
		t.Fatal("аннотация 400 символов не должна влезать целиком на этой странице")
	}
	if !strings.Contains(res.Text, "...") {
		t.Fatal("усечённые аннотации должны заканчиваться многоточием")
	}
	mustFitTelegram(t, res.Text)
}

// Кнопки навигации поиска: первая страница — только «Вперёд», средняя — обе,
// последняя — только «Назад»; хэш запроса восстановим в запрос.
func TestInlineKeyboardNavigationMatrix(t *testing.T) {
	f := newFormatter(3, 300, nil)
	query := "тестовый запрос"
	hash := shortHash(query)
	var data []bookInfo
	for i := 1; i <= 7; i++ {
		data = append(data, bookInfo{UID: fmt.Sprintf("%020d", i), Title: fmt.Sprintf("Книга %d", i)})
	}
	results := []searchResultItem{{Type: "title", Name: "к", Data: data}}

	kb := f.createInlineKeyboard(results, 0, query)
	if len(kb) != 4 {
		t.Fatalf("ожидалось 3 строки книг + навигация, строк: %d", len(kb))
	}
	nav := kb[3]
	if len(nav) != 1 || nav[0].Text != "Вперед ➡️" ||
		nav[0].CallbackData != fmt.Sprintf("search_page_1_%s", hash) {
		t.Fatalf("навигация первой страницы некорректна: %+v", nav)
	}

	kb = f.createInlineKeyboard(results, 1, query)
	nav = kb[len(kb)-1]
	if len(nav) != 2 ||
		nav[0].Text != "⬅️ Назад" || nav[0].CallbackData != fmt.Sprintf("search_page_0_%s", hash) ||
		nav[1].Text != "Вперед ➡️" || nav[1].CallbackData != fmt.Sprintf("search_page_2_%s", hash) {
		t.Fatalf("навигация средней страницы некорректна: %+v", nav)
	}

	kb = f.createInlineKeyboard(results, 2, query)
	nav = kb[len(kb)-1]
	if len(nav) != 1 || nav[0].Text != "⬅️ Назад" ||
		nav[0].CallbackData != fmt.Sprintf("search_page_1_%s", hash) {
		t.Fatalf("навигация последней страницы некорректна: %+v", nav)
	}

	if got := f.queryByHash(hash); got != query {
		t.Fatalf("хэш запроса не восстановился: %q", got)
	}

	// Ровно полная последняя страница: «Вперёд» уже нет.
	var data6 []bookInfo
	for i := 1; i <= 6; i++ {
		data6 = append(data6, bookInfo{UID: fmt.Sprintf("%020d", i), Title: fmt.Sprintf("Книга %d", i)})
	}
	results6 := []searchResultItem{{Type: "title", Name: "к", Data: data6}}
	kb = f.createInlineKeyboard(results6, 1, query)
	nav = kb[len(kb)-1]
	if len(nav) != 1 || nav[0].Text != "⬅️ Назад" {
		t.Fatalf("на последней полной странице не ожидается «Вперёд»: %+v", nav)
	}

	// Одна страница — строки навигации нет вовсе.
	var data3 []bookInfo
	for i := 1; i <= 3; i++ {
		data3 = append(data3, bookInfo{UID: fmt.Sprintf("%020d", i), Title: fmt.Sprintf("Книга %d", i)})
	}
	results3 := []searchResultItem{{Type: "title", Name: "к", Data: data3}}
	if kb = f.createInlineKeyboard(results3, 0, query); len(kb) != 3 {
		t.Fatalf("для одной страницы навигация не ожидается, строк: %d", len(kb))
	}
}

// Кнопки навигации серии: тот же матричный набор, хэш имени серии
// восстановим в имя.
func TestSeriesKeyboardNavigationMatrix(t *testing.T) {
	f := newFormatter(3, 300, nil)
	seriesName := "Хроники Отладки"
	hash := shortHash(seriesName)
	var books []bookInfo
	for i := 1; i <= 7; i++ {
		books = append(books, bookInfo{UID: fmt.Sprintf("%020d", i), Title: fmt.Sprintf("Книга %d", i), Serno: i})
	}

	kb := f.createSeriesBooksKeyboard(books, seriesName, 0)
	nav := kb[len(kb)-1]
	if len(nav) != 1 || nav[0].Text != "Вперед ➡️" ||
		nav[0].CallbackData != fmt.Sprintf("series_page_1_%s", hash) {
		t.Fatalf("навигация первой страницы серии некорректна: %+v", nav)
	}

	kb = f.createSeriesBooksKeyboard(books, seriesName, 1)
	nav = kb[len(kb)-1]
	if len(nav) != 2 || nav[0].CallbackData != fmt.Sprintf("series_page_0_%s", hash) ||
		nav[1].CallbackData != fmt.Sprintf("series_page_2_%s", hash) {
		t.Fatalf("навигация средней страницы серии некорректна: %+v", nav)
	}

	kb = f.createSeriesBooksKeyboard(books, seriesName, 2)
	nav = kb[len(kb)-1]
	if len(nav) != 1 || nav[0].Text != "⬅️ Назад" ||
		nav[0].CallbackData != fmt.Sprintf("series_page_1_%s", hash) {
		t.Fatalf("навигация последней страницы серии некорректна: %+v", nav)
	}

	if got := f.seriesNameByHash(hash); got != seriesName {
		t.Fatalf("имя серии не восстановилось из хэша: %q", got)
	}

	var three []bookInfo
	for i := 1; i <= 3; i++ {
		three = append(three, bookInfo{UID: fmt.Sprintf("%020d", i), Title: fmt.Sprintf("Книга %d", i), Serno: i})
	}
	if kb = f.createSeriesBooksKeyboard(three, seriesName, 0); len(kb) != 3 {
		t.Fatalf("для одной страницы серии навигация не ожидается, строк: %d", len(kb))
	}
}

// E2E: поиск с длинными аннотациями — полная страница, пагинация вперёд/назад,
// валидность результатов (каждая книга ровно один раз), сообщение в лимите.
func TestSearchE2EWithLongAnnotations(t *testing.T) {
	var books []seedBook
	for i := 1; i <= 12; i++ {
		books = append(books, seedBook{
			uid: uint64(i), title: fmt.Sprintf("Тестовая книга %02d", i),
			auth: "Автор Тестович", ext: "fb2", genre: "classic", lang: "ru",
			annotation: strings.Repeat("я", 200),
		})
	}
	st, cfg := seedStore(t, books)
	f := newFakeTelegram(t)
	b := New(st, covers.NewCache(st, cfg), cfg)
	setSetting(t, st, "GOSOPDS_TELEBOT_BOOKSPERPAGE", "10")
	setSetting(t, st, "GOSOPDS_TELEBOT_MAXSEARCHRESULTS", "20")
	ctx := context.Background()
	bs := loadBotSettings(st, cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")

	b.handleUpdate(ctx, api, bs, msgUpdate(1, 100, 100, "тестовая книга"))
	edits := callsOf(f.snapshot(), "editMessageText")
	if len(edits) == 0 {
		t.Fatal("нет сообщения с результатами")
	}
	first := edits[0].Params["text"]
	mustFitTelegram(t, first)
	if n := countBookMarks(first); n != 10 {
		t.Fatalf("на первой странице должно быть 10 книг, получилось %d:\n%s", n, first)
	}
	if hasCutoff(first) {
		t.Fatal("полная страница должна помещаться в лимит")
	}
	rows := keyboardRows(t, edits[0])
	if len(rows) != 11 {
		t.Fatalf("ожидалось 10 кнопок книг + навигация, строк: %d", len(rows))
	}
	next := callbackWithData(rows, "search_page_1_")
	if next == "" {
		t.Fatal("кнопка «Вперёд» отсутствует")
	}

	b.handleUpdate(ctx, api, bs, cbUpdate(2, 100, 77, 100, next))
	edits = callsOf(f.snapshot(), "editMessageText")
	second := edits[len(edits)-1].Params["text"]
	mustFitTelegram(t, second)
	if n := countBookMarks(second); n != 2 {
		t.Fatalf("на второй странице должно быть 2 книг, получилось %d", n)
	}

	// Валидность поиска: все 12 книг присутствуют ровно по разу на двух страницах.
	combined := first + "\n" + second
	for i := 1; i <= 12; i++ {
		name := fmt.Sprintf("Тестовая книга %02d", i)
		if c := strings.Count(combined, name); c != 1 {
			t.Fatalf("книга %q встречается %d раз на страницах, ожидался 1", name, c)
		}
	}

	back := callbackWithData(keyboardRows(t, edits[len(edits)-1]), "search_page_0_")
	if back == "" {
		t.Fatal("кнопка «Назад» отсутствует")
	}
	b.handleUpdate(ctx, api, bs, cbUpdate(3, 100, 77, 100, back))
	edits = callsOf(f.snapshot(), "editMessageText")
	if !strings.Contains(edits[len(edits)-1].Params["text"], "Найденные книги (1-10 из 12)") {
		t.Fatal("навигация назад не сработала")
	}

	// Пустой запрос — понятное сообщение.
	b.handleUpdate(ctx, api, bs, msgUpdate(4, 100, 100, "zzzничегонет"))
	if !contains(texts(f.snapshot(), "editMessageText"), "ничего не найдено") {
		t.Fatal("пустой результат должен сопровождаться сообщением «ничего не найдено»")
	}
}

// E2E: серия с длинными заголовками и аннотациями — аннотации ужимаются
// под бюджет динамически, все книги страницы помещаются в одно сообщение и
// не превышают лимит Telegram; кнопки скачивания остаются для всех книг.
func TestSeriesE2EOverflowGuard(t *testing.T) {
	var books []seedBook
	for i := 1; i <= 10; i++ {
		books = append(books, seedBook{
			uid: uint64(i), title: strings.Repeat("Т", 150) + fmt.Sprintf(" том %02d", i),
			auth: "Автор Тестович", ext: "fb2", series: "Длинная Серия", serno: i,
			genre: "classic", lang: "ru", annotation: strings.Repeat("я", 200),
		})
	}
	st, cfg := seedStore(t, books)
	f := newFakeTelegram(t)
	b := New(st, covers.NewCache(st, cfg), cfg)
	ctx := context.Background()
	bs := loadBotSettings(st, cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")

	b.handleUpdate(ctx, api, bs, msgUpdate(1, 100, 100, "Длинная Серия"))
	edits := callsOf(f.snapshot(), "editMessageText")
	if len(edits) == 0 {
		t.Fatal("нет сообщения серии")
	}
	text := edits[len(edits)-1].Params["text"]
	if !strings.Contains(text, "📚 <b>Серия: Длинная Серия</b>") {
		t.Fatalf("сообщение серии некорректно:\n%s", text)
	}
	mustFitTelegram(t, text)
	if hasCutoff(text) {
		t.Fatal("страница серии не должна обрезаться — аннотации поджимаются под бюджет")
	}
	if n := strings.Count(text, "📖 <b>"); n != 10 {
		t.Fatalf("все 10 книг должны поместиться после ужимания аннотаций, получилось %d", n)
	}
	if strings.Contains(text, strings.Repeat("я", 200)) {
		t.Fatal("аннотация 200 символов не должна влезать целиком при длинных заголовках")
	}
	rows := keyboardRows(t, edits[len(edits)-1])
	if len(rows) != 10 {
		t.Fatalf("ожидалось 10 кнопок книг, строк: %d", len(rows))
	}
}

// Найденные серии в результатах поиска должны быть кликабельными:
// кнопки show_series_ стоят в начале клавиатуры (перед кнопками книг),
// хэш имени серии регистрируется и восстановим из callback-а.
func TestInlineKeyboardSeriesButtons(t *testing.T) {
	f := newFormatter(3, 300, nil)
	query := "хроники"
	var alpha, beta []bookInfo
	for i := 1; i <= 4; i++ {
		alpha = append(alpha, bookInfo{UID: fmt.Sprintf("%020d", i), Title: fmt.Sprintf("Альфа %d", i), Serno: i})
	}
	for i := 1; i <= 2; i++ {
		beta = append(beta, bookInfo{UID: fmt.Sprintf("%030d", i), Title: fmt.Sprintf("Бета %d", i), Serno: i})
	}
	results := []searchResultItem{
		{Type: "series", Name: "Хроники Альфа", Data: alpha},
		{Type: "series", Name: "Хроники Бета", Data: beta},
	}

	kb := f.createInlineKeyboard(results, 0, query)
	// 2 строки серий + 3 строки книг (страница 1 из 2) + строка навигации.
	if len(kb) != 6 {
		t.Fatalf("ожидалось 6 строк (2 серии + 3 книги + навигация), строк: %d", len(kb))
	}
	wants := []struct{ name, text string }{
		{"Хроники Альфа", "📚 Хроники Альфа"},
		{"Хроники Бета", "📚 Хроники Бета"},
	}
	for i, want := range wants {
		row := kb[i]
		if len(row) != 1 || row[0].Text != want.text {
			t.Fatalf("строка %d: ожидалась кнопка серии %q, получено %+v", i, want.text, row)
		}
		wantData := "show_series_" + shortHash(want.name)
		if row[0].CallbackData != wantData {
			t.Fatalf("строка %d: callback = %q, ожидался %q", i, row[0].CallbackData, wantData)
		}
		if len(row[0].CallbackData) > 64 {
			t.Fatalf("callback data %q длиннее 64 байт", row[0].CallbackData)
		}
		if got := f.seriesNameByHash(strings.TrimPrefix(row[0].CallbackData, "show_series_")); got != want.name {
			t.Fatalf("имя серии %q не восстановилось из хэша, получено %q", want.name, got)
		}
	}
	// Кнопки книг сохраняются после кнопок серий.
	if !strings.HasPrefix(kb[2][0].CallbackData, "book_") || !strings.HasPrefix(kb[4][0].CallbackData, "book_") {
		t.Fatalf("кнопки книг отсутствуют после кнопок серий: %+v", kb[2:5])
	}
	nav := kb[5]
	if len(nav) != 1 || nav[0].Text != "Вперед ➡️" ||
		nav[0].CallbackData != fmt.Sprintf("search_page_1_%s", shortHash(query)) {
		t.Fatalf("навигация некорректна: %+v", nav)
	}

	// На второй странице кнопки серий по-прежнему в начале клавиатуры.
	kb = f.createInlineKeyboard(results, 1, query)
	if len(kb) != 6 || !strings.HasPrefix(kb[0][0].CallbackData, "show_series_") {
		t.Fatalf("кнопки серий должны оставаться в начале клавиатуры на любой странице: %+v", kb)
	}
	if kb[5][0].Text != "⬅️ Назад" {
		t.Fatalf("навигация последней страницы некорректна: %+v", kb[5])
	}
}

// E2E: запрос находит несколько серий — сообщение перечисляет серии,
// клик по кнопке серии открывает список книг именно этой серии.
func TestSearchSeriesButtonsE2E(t *testing.T) {
	var books []seedBook
	uid := uint64(1)
	for i := 1; i <= 3; i++ {
		books = append(books, seedBook{uid: uid, title: fmt.Sprintf("Тестовый Том %d", i), auth: "Сергеев С", ext: "fb2", series: "Хроники Тестовые", serno: i, genre: "classic", lang: "ru"})
		uid++
	}
	for i := 1; i <= 2; i++ {
		books = append(books, seedBook{uid: uid, title: fmt.Sprintf("Пробная Книга %d", i), auth: "Сергеев С", ext: "fb2", series: "Хроники Пробные", serno: i, genre: "classic", lang: "ru"})
		uid++
	}
	st, cfg := seedStore(t, books)
	f := newFakeTelegram(t)
	b := New(st, covers.NewCache(st, cfg), cfg)
	ctx := context.Background()
	bs := loadBotSettings(st, cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")

	b.handleUpdate(ctx, api, bs, msgUpdate(1, 100, 100, "Хроники"))
	edits := callsOf(f.snapshot(), "editMessageText")
	if len(edits) == 0 {
		t.Fatal("нет сообщения с результатами поиска")
	}
	text := edits[0].Params["text"]
	if !strings.Contains(text, "Найденные серии") || !strings.Contains(text, "Хроники Тестовые") || !strings.Contains(text, "Хроники Пробные") {
		t.Fatalf("серии не перечислены в сообщении:\n%s", text)
	}
	rows := keyboardRows(t, edits[0])
	// 2 строки серий + 5 строк книг; пагинация не нужна (5 <= booksPerPage).
	if len(rows) != 7 {
		t.Fatalf("ожидалось 2 строки серий + 5 строк книг, строк: %d", len(rows))
	}

	// Кнопка серии «Хроники Пробные» должна быть кликабельной.
	var seriesData string
	for _, row := range rows {
		if len(row) == 1 && strings.Contains(row[0].Text, "Пробные") && strings.HasPrefix(row[0].CallbackData, "show_series_") {
			seriesData = row[0].CallbackData
		}
	}
	if seriesData == "" {
		t.Fatalf("кликабельная кнопка серии «Хроники Пробные» отсутствует:\n%+v", rows)
	}

	b.handleUpdate(ctx, api, bs, cbUpdate(2, 100, 77, 100, seriesData))
	edits = callsOf(f.snapshot(), "editMessageText")
	seriesText := edits[len(edits)-1].Params["text"]
	if !strings.Contains(seriesText, "📚 <b>Серия: Хроники Пробные</b>") || !strings.Contains(seriesText, "всего 2") {
		t.Fatalf("клик по кнопке серии не открыл список книг серии:\n%s", seriesText)
	}
	mustFitTelegram(t, seriesText)
}

// Регрессия: секция «Найденные серии» раньше была неограниченной — 50 серий
// с длинными именами выдавали сообщение длиннее лимита Telegram (4096
// кодовых точек), которое Telegram отклоняет целиком. Секции серий теперь
// ограничены: не больше seriesInfoMaxItems строк, имена усечены до
// seriesInfoNameLimit, остаток свёрнут в «…и ещё N».
func TestSeriesSectionFitsTelegramLimit(t *testing.T) {
	f := newFormatter(10, 300, nil)
	genreMap := map[string]string{"classic": "Русская классика"}

	// 50 серий (потолок maxSearchResults), имена по 149 кодовых точек.
	var results []searchResultItem
	for i := 0; i < 50; i++ {
		name := fmt.Sprintf("%s %02d", strings.Repeat("С", 147), i)
		results = append(results, searchResultItem{
			Type: "series",
			Name: name,
			Data: []bookInfo{{
				UID: fmt.Sprintf("%020d", i), Title: "Книга серии " + fmt.Sprintf("%02d", i),
				Author: "Автор Тестович", Series: name, Genre: "classic", Year: "2020",
				Size: 204800, Ext: "fb2", Serno: 1,
				Annotation: strings.Repeat("я", 300),
			}},
		})
	}

	// Секция «Найденные серии» (mixed-выдача).
	res := f.formatSearchResults(results, "mixed", "проверка", 0, genreMap)
	mustFitTelegram(t, res.Text)
	if n := strings.Count(res.Text, "• <b>"); n != seriesInfoMaxItems {
		t.Fatalf("секция серий должна быть ограничена %d строками, получилось %d", seriesInfoMaxItems, n)
	}
	if !strings.Contains(res.Text, "…и ещё 40") {
		t.Fatalf("ожидалась свёртка остатка серий «…и ещё 40»:\n%s", res.Text)
	}
	// В самой секции серий длинное имя усечено (в строках книг полное имя
	// серии допустимо — они под бюджетом отсечки).
	section := res.Text
	if i := strings.Index(res.Text, "Найденные книги"); i >= 0 {
		section = res.Text[:i]
	}
	if strings.Contains(section, strings.Repeat("С", 147)) {
		t.Fatalf("длинное имя серии не должно печататься целиком в секции серий:\n%s", section)
	}
	if !strings.Contains(section, strings.Repeat("С", 27)+"...") {
		t.Fatalf("имя серии в секции должно быть усечено до %d точек:\n%s", seriesInfoNameLimit, section)
	}
	if n := countBookMarks(res.Text); n != 10 {
		t.Fatalf("ожидалось 10 книг на странице, получилось %d", n)
	}

	// Секция «Серии автора» (author-выдача, первая страница): серии
	// собираются из книг, найденных по автору.
	var authorResults []searchResultItem
	for i := 0; i < 50; i++ {
		name := fmt.Sprintf("%s %02d", strings.Repeat("С", 147), i)
		authorResults = append(authorResults, searchResultItem{
			Type: "author",
			Name: fmt.Sprintf("Автор %02d", i),
			Data: []bookInfo{{
				UID: fmt.Sprintf("%020d", i), Title: "Книга серии " + fmt.Sprintf("%02d", i),
				Author: fmt.Sprintf("Автор %02d", i), Series: name, Genre: "classic", Year: "2020",
				Size: 204800, Ext: "fb2", Serno: 1,
				Annotation: strings.Repeat("я", 300),
			}},
		})
	}
	res = f.formatSearchResults(authorResults, "author", "проверка", 0, genreMap)
	mustFitTelegram(t, res.Text)
	if !strings.Contains(res.Text, "Серии автора:") {
		t.Fatalf("ожидалась секция «Серии автора»:\n%s", res.Text)
	}
	if n := strings.Count(res.Text, "• <b>"); n != seriesInfoMaxItems {
		t.Fatalf("секция серий автора должна быть ограничена %d строками, получилось %d", seriesInfoMaxItems, n)
	}
	if !strings.Contains(res.Text, "…и ещё 40") {
		t.Fatalf("ожидалась свёртка остатка серий автора «…и ещё 40»:\n%s", res.Text)
	}
}
