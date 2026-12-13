package booktracker

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"

	"gosopds/internal/torrent"
)

var digitsRe = regexp.MustCompile(`^\d+$`)

func parseTopicID(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("booktracker: пустая ссылка на тему")
	}
	if digitsRe.MatchString(raw) {
		return raw, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("booktracker: разбор ссылки на тему: %v", err)
	}
	if id := strings.TrimSpace(u.Query().Get("t")); id != "" {
		if digitsRe.MatchString(id) {
			return id, nil
		}
	}
	return "", fmt.Errorf("booktracker: не удалось извлечь id темы из %q", raw)
}

func topicURLFor(raw, topicID string) (string, error) {
	raw = strings.TrimSpace(raw)
	if u, err := url.Parse(raw); err == nil && u.Scheme != "" && u.Host != "" {
		if u.Scheme != "https" && !isLoopbackHost(u.Hostname()) {
			return "", fmt.Errorf("booktracker: тема доступна только по https (http разрешён лишь для localhost): %q", raw)
		}
		return raw, nil
	}
	return fmt.Sprintf("%s/viewtopic.php?t=%s", defaultBase, topicID), nil
}

func isLoopbackHost(host string) bool {
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

const messageMarker = `class="message`

// firstPostHTML отрезает HTML темы до начала второго поста: magnet-ссылки из
// ответов и цитат в них не должны попадать в выдачу (BUG-69/BUG-70). Маркер —
// начало сообщения поста TorrentPier/phpBB; если маркер не найден, документ
// возвращается целиком (best effort для чужих движков).
func firstPostHTML(html string) string {
	i := strings.Index(html, messageMarker)
	if i < 0 {
		return html
	}
	rest := html[i+len(messageMarker):]
	j := strings.Index(rest, messageMarker)
	if j < 0 {
		return html
	}
	return html[:i+len(messageMarker)+j]
}

type MagnetRef struct {
	Magnet string
	Hash   string
}

var (
	magnetPlainRe = regexp.MustCompile(`magnet:[^"'\s<>]+`)
	magnetEncRe   = regexp.MustCompile(`magnet%3[aA]%3[fF][^"'\s<>]*`)
	downloadRe    = regexp.MustCompile(`(?:dl|l)\.php\?[^"'\s<>]*\bu=([^"'\s<>]+)`)
)

// ExtractMagnets находит magnet-ссылки в HTML темы (прямые, URL-кодированные
// и через download-ссылки) только в первом посте, возвращает их в порядке
// появления; дубликаты по info-hash отсеиваются (сохраняется последнее
// вхождение). Ответы и цитаты в них игнорируются (BUG-69/BUG-70).
func ExtractMagnets(html string) []MagnetRef {
	html = firstPostHTML(html)
	html = strings.ReplaceAll(html, "&amp;", "&")

	var refs []MagnetRef
	seen := map[string]int{}
	add := func(raw string, encoded bool) {
		raw = strings.TrimRight(raw, `"',;`)
		if encoded {
			if decoded, err := url.QueryUnescape(raw); err == nil && strings.HasPrefix(strings.ToLower(decoded), "magnet:") {
				raw = decoded
			}
		}
		m, err := torrent.ParseMagnet(raw)
		if err != nil {
			return
		}
		if idx, ok := seen[m.InfoHash]; ok {
			refs[idx] = MagnetRef{Magnet: raw, Hash: m.InfoHash}
			return
		}
		seen[m.InfoHash] = len(refs)
		refs = append(refs, MagnetRef{Magnet: raw, Hash: m.InfoHash})
	}
	for _, c := range magnetPlainRe.FindAllString(html, -1) {
		add(c, false)
	}
	for _, enc := range magnetEncRe.FindAllString(html, -1) {
		add(enc, true)
	}
	for _, m := range downloadRe.FindAllStringSubmatch(html, -1) {
		add(m[1], true)
	}
	return refs
}

// PickLatest выбирает magnet для применения:
//   - если текущий хэш присутствует в теме — обновления нет (nil);
//   - если текущий хэш пуст или отсутствует в теме — применяется самый
//     последний magnet в порядке появления (свежая правка первого поста).
func PickLatest(found []MagnetRef, currentHash string) *MagnetRef {
	if currentHash != "" {
		for _, f := range found {
			if f.Hash == currentHash {
				return nil
			}
		}
	}
	if len(found) == 0 {
		return nil
	}
	ref := found[len(found)-1]
	return &ref
}
