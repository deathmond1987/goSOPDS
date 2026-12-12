package scan

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const stripSymbols = " »«'\"&\n-.#\\`"

const unknownGenre = "Unknown genre"

var langCyrillic = "АБВГДЕЁЖЗИЙКЛМНОПРСТУФХЦЧШЩЬЫЪЭЮЯабвгдеёжзийклмнопрстуфхцчшщьыъэюя"
var langLatin = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
var langDigits = "0123456789"

func langCode(s string) int {
	if s == "" {
		return 9
	}
	r, _ := utf8.DecodeRuneInString(s)
	switch {
	case strings.ContainsRune(langCyrillic, r):
		return 1
	case strings.ContainsRune(langLatin, r):
		return 2
	case strings.ContainsRune(langDigits, r):
		return 3
	}
	return 9
}

var builtinLangs = map[string]string{
	"AZ":    "Азербайджанский",
	"SQ":    "Албанский",
	"EN-US": "Амер. английский",
	"EN":    "Английский",
	"HYE":   "Армянский",
	"HY":    "Армянский",
	"BA":    "Башкирский",
	"BE":    "Белорусский",
	"BG":    "Болгарский",
	"HU":    "Венгерский",
	"VI":    "Вьетнамский",
	"EL":    "Греческий",
	"KA":    "Грузинский",
	"DA":    "Датский",
	"HE":    "Иврит",
	"IO":    "Идо",
	"ID":    "Индонезийский",
	"GA":    "Ирландский",
	"IS":    "Исландский",
	"ES":    "Испанский",
	"SP":    "Испанский",
	"IT":    "Итальянский",
	"KK":    "Казахский",
	"CA":    "Каталанский",
	"ZH":    "Китайский",
	"KO":    "Корейский",
	"LV":    "Латвийский",
	"LA":    "Латинский",
	"LT":    "Литовский",
	"MK":    "Македонский",
	"DE":    "Немецкий",
	"NE":    "Непальский",
	"NL":    "Нидерландский",
	"NO":    "Норвежский",
	"IE":    "Окциденталь",
	"PL":    "Польский",
	"PT":    "Португальский",
	"RO":    "Румынский",
	"RU":    "Русский",
	"RU~":   "Русский",
	"RU-RU": "Русский",
	"RU-":   "Русский",
	"UND":   "Русский",
	"SR":    "Сербский",
	"SK":    "Словацкий",
	"TG":    "Таджикский",
	"TT":    "Татарский",
	"TR":    "Турецкий",
	"UZ":    "Узбекский",
	"UA":    "Украинский",
	"UK":    "Украинский",
	"FI":    "Финский",
	"FR":    "Французский",
	"HR":    "Хорватский",
	"CU":    "Церк. Славянский",
	"CE":    "Чеченский",
	"CS":    "Чешский",
	"CV":    "Чувашский",
	"SV":    "Шведский",
	"EO":    "Эсперанто",
	"ET":    "Эстонский",
	"SH":    "Якутский",
	"SAH":   "Якутский",
	"JA":    "Японский",
}

func loadLangs(rootLib string) map[string]string {
	langs := make(map[string]string, len(builtinLangs))
	for k, v := range builtinLangs {
		langs[k] = v
	}
	raw, err := os.ReadFile(filepath.Join(rootLib, "Languages.txt"))
	if err != nil {
		return langs
	}
	var custom map[string]string
	if json.Unmarshal(raw, &custom) == nil {
		for k, v := range custom {
			langs[strings.ToUpper(k)] = v
		}
	}
	return langs
}
