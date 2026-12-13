package charset

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	xunicode "golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

var declRe = regexp.MustCompile(`(?i)<\?xml[^>]*encoding\s*=\s*["']([^"']+)["']`)

var encAttrDQ = regexp.MustCompile(`(?i)(<\?xml[^>]*?\bencoding\s*=\s*)"[^"]*"`)
var encAttrSQ = regexp.MustCompile(`(?i)(<\?xml[^>]*?\bencoding\s*=\s*)'[^']*'`)

var named = map[string]encoding.Encoding{
	"windows-1251": charmap.Windows1251,
	"cp1251":       charmap.Windows1251,
	"1251":         charmap.Windows1251,
	"ansi-1251":    charmap.Windows1251,
	"koi8-r":       charmap.KOI8R,
	"koi8rus":      charmap.KOI8R,
	"koi8-ru":      charmap.KOI8R,
	"koi8-u":       charmap.KOI8U,
	"koi8u":        charmap.KOI8U,
	"iso-8859-5":   charmap.ISO8859_5,
	"iso8859-5":    charmap.ISO8859_5,
	"iso-8859-1":   charmap.ISO8859_1,
	"iso8859-1":    charmap.ISO8859_1,
	"latin1":       charmap.ISO8859_1,
	"latin-1":      charmap.ISO8859_1,
	"iso-8859-2":   charmap.ISO8859_2,
	"windows-1252": charmap.Windows1252,
	"cp1252":       charmap.Windows1252,
}

var fallbackEncodings = []struct {
	name string
	enc  encoding.Encoding
}{
	{"cp1251", charmap.Windows1251},
	{"koi8-r", charmap.KOI8R},
	{"8859-5", charmap.ISO8859_5},
	{"utf-8", xunicode.UTF8},
}

const fallbackMargin = 1.25
const fallbackScoreSample = 64 << 10

var uniFreq = map[rune]float64{
	'о': 10.97, 'е': 8.45, 'а': 6.32, 'и': 5.48, 'н': 5.35, 'т': 5.15,
	'с': 4.54, 'в': 4.45, 'р': 4.35, 'к': 3.49, 'л': 3.49, 'м': 3.21,
	'д': 2.93, 'п': 2.81, 'у': 2.62, 'я': 2.01, 'ы': 1.90, 'ь': 1.84,
	'б': 1.64, 'г': 1.64, 'ч': 1.45, 'й': 1.21, 'ж': 0.99, 'ш': 0.94,
	'ю': 0.64, 'х': 0.63, 'ц': 0.48, 'э': 0.77, 'щ': 0.36, 'ъ': 0.40,
	'ф': 0.26, 'ё': 0.11,
}

var commonWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`и в во не что он она оно они мы вы я ты на с со у к ко от до из за над под перед через среди без при по про для но а да нет ли же бы был была было были быть есть ни то тот эта этот эти та те мой твоя наш ваша свое свой такая такие каждый вся весь все всего ничего иногда всегда никогда теперь потом раньше сразу опять снова еще уже даже просто именно действительно конечно может могут можно нужно должен должна должны очень почти совсем здесь там куда где когда пока если чтобы как так тогда потому поэтому затем также более менее самый несколько много мало сколько слишком достаточно полностью частично возможно вероятно наверняка обязательно вдруг
	раз два три четыре пять шесть семь восемь девять десять год время день ночь утро вечер час минута неделя месяц сутки человек люди муж жена отец мать сын дочь дети ребенок друг дом окно дверь комната стена пол крыша рука нога голова лицо глаз глаза смех крик голос звук музыка свет тень вода огонь земля небо солнце звезда луна море река озеро лес поле трава цветок дерево ветер дождь снег лед холод жар тепло тихо гром молния
	работа дело жизнь смерть любовь война мир город деревня страна народ имя название история наука знание вопрос ответ задача пример правило закон право долг честь правда ложь обман надежда страх радость грусть сердце душа мысль сила победа книга текст слово язык письмо буква страница строка
	говорил говорила сказал сказала спросил спросила ответил ответила подумал посмотрел увидел услышал взял пошел пошла пошли шел шла начал начала начали стал стала стало кончил делать сделал сделала делают знать понять понял смотреть слушать читать написал жить жил умер любить любили видеть видел думал бежал стоял сидел лежал летел идти ехал пришел ушел вернулся открыл закрыл искать нашел найти потерял помнить вспомнил забыть поверил решать решил
	большой маленькая малый новый старая старый первый второй третий добрый красный зеленый синий черный белый светлый темный высокий низкий длинный короткий широкий узкий тяжелый легкий сильный слабый быстрый медленный тихий громкий теплый холодный счастливый красивый умный глупый простой сложный важный главный последний следующий предыдущий
	привет мир это тест инженер вообще солдат корабль полет звезда планета ракета экспедиция открытие исследование поиск находка след шаг дорога путь конец начало середина край граница отчет запись тетрадь карандаш ручка стол стул железо сталь металл камень песок гора холм равнина степь тайга тундра пустыня океан остров залив бухта берег пляж скала пещера дрова уголь нефть газ энергия ток провод лампа свеча пламя дым туман облако`) {
		commonWords[w] = true
	}
	for w := range commonWords {
		for _, r := range w {
			if r < 'а' || r > 'я' {
				delete(commonWords, w)
				break
			}
		}
	}
}

func ToUTF8(data []byte) []byte {
	if utf8.Valid(data) {
		return data
	}
	if enc := sniff(data); enc != nil {
		if out, _, err := transform.Bytes(enc.NewDecoder(), data); err == nil {
			return markUTF8(out)
		}
	}
	return markUTF8(pickFallback(data))
}

func pickFallback(data []byte) []byte {
	type result struct {
		out   []byte
		cp    bool
		total float64
	}
	var results []result
	for _, f := range fallbackEncodings {
		out, _, err := transform.Bytes(f.enc.NewDecoder(), data)
		if err != nil {
			continue
		}
		results = append(results, result{
			out:   out,
			cp:    f.name == "cp1251",
			total: scoreText(out),
		})
	}
	if len(results) == 0 {
		return data
	}
	best := 0
	for i := range results {
		if results[i].total > results[best].total {
			best = i
		}
	}
	var second float64
	secondSet := false
	for i := range results {
		if i != best && (!secondSet || results[i].total > second) {
			second, secondSet = results[i].total, true
		}
	}
	b := results[best]
	if !b.cp && b.total > 0 && (!secondSet || b.total >= fallbackMargin*second) {
		return b.out
	}
	for _, r := range results {
		if r.cp {
			return r.out
		}
	}
	return data
}

func scoreText(data []byte) float64 {
	if len(data) > fallbackScoreSample {
		data = data[:fallbackScoreSample]
	}
	s := string(data)
	tokens := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	var matched int
	for _, t := range tokens {
		if utf8.RuneCountInString(t) >= 2 && commonWords[t] {
			matched++
		}
	}
	cov := 0.0
	if len(tokens) > 0 {
		cov = float64(matched) / float64(len(tokens))
	}
	var total float64
	var letters int
	for _, r := range s {
		switch {
		case r >= 'а' && r <= 'я' || r == 'ё':
			letters++
			total += uniWeight(r)
		case r >= 'А' && r <= 'Я' || r == 'Ё':
			letters++
			total += uniWeight(unicode.ToLower(r))
		case strings.ContainsRune("ђѓѕјљњћќџ", r):
			total -= 10
		case r >= 0x0400 && r <= 0x04FF:
			total += 1
		case r >= 0x2500 && r <= 0x25FF:
			total -= 30
		case unicode.IsLetter(r):
			total -= 5
		case unicode.IsDigit(r):
			total += 0.5
		}
	}
	if letters == 0 {
		return -1000
	}
	return cov*200 + total/float64(utf8.RuneCountInString(s))*100
}

func uniWeight(r rune) float64 {
	if f, ok := uniFreq[r]; ok {
		return f * 2
	}
	return 2
}

func markUTF8(data []byte) []byte {
	data = encAttrDQ.ReplaceAll(data, []byte("${1}\"utf-8\""))
	return encAttrSQ.ReplaceAll(data, []byte("${1}\"utf-8\""))
}

func sniff(data []byte) encoding.Encoding {
	head := data
	if len(head) > 256 {
		head = head[:256]
	}
	m := declRe.FindSubmatch(head)
	if m == nil {
		return nil
	}
	name := strings.ToLower(strings.TrimSpace(string(m[1])))
	name = strings.ReplaceAll(name, "_", "-")
	return named[name]
}
