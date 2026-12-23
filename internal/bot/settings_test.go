package bot

import (
	"testing"
)

// clampDefaults защищает клавиатуру от неоправданно больших настроек:
// завышенные значения усекаются до maxListLimit, неотрицательные — заменяются
// дефолтами, разумные значения не изменяются.
func TestClampDefaultsCapsListSizes(t *testing.T) {
	st, cfg := seedStore(t, defaultBooks)

	// Завышенные значения — усекаются потолком.
	setSetting(t, st, "GOSOPDS_TELEBOT_BOOKSPERPAGE", "10000")
	setSetting(t, st, "GOSOPDS_TELEBOT_MAXSEARCHRESULTS", "5000")
	bs := loadBotSettings(st, cfg).clampDefaults()
	if bs.booksPerPage != maxListLimit {
		t.Fatalf("booksPerPage должен быть урезан до %d, получено %d", maxListLimit, bs.booksPerPage)
	}
	if bs.maxSearchResults != maxListLimit {
		t.Fatalf("maxSearchResults должен быть урезан до %d, получено %d", maxListLimit, bs.maxSearchResults)
	}

	// Разумные значения проходят без изменений.
	setSetting(t, st, "GOSOPDS_TELEBOT_BOOKSPERPAGE", "7")
	setSetting(t, st, "GOSOPDS_TELEBOT_MAXSEARCHRESULTS", "12")
	bs = loadBotSettings(st, cfg).clampDefaults()
	if bs.booksPerPage != 7 || bs.maxSearchResults != 12 {
		t.Fatalf("разумные значения изменены: booksPerPage=%d maxSearchResults=%d",
			bs.booksPerPage, bs.maxSearchResults)
	}

	// Отрицательные и нулевые значения — дефолты.
	setSetting(t, st, "GOSOPDS_TELEBOT_BOOKSPERPAGE", "-5")
	setSetting(t, st, "GOSOPDS_TELEBOT_MAXSEARCHRESULTS", "0")
	bs = loadBotSettings(st, cfg).clampDefaults()
	if bs.booksPerPage != defaultBooksPerPage {
		t.Fatalf("booksPerPage=-5 должен дать дефолт %d, получено %d", defaultBooksPerPage, bs.booksPerPage)
	}
	if bs.maxSearchResults != defaultMaxSearchResults {
		t.Fatalf("maxSearchResults=0 должен дать дефолт %d, получено %d", defaultMaxSearchResults, bs.maxSearchResults)
	}
}
