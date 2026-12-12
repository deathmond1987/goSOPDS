package rutracker

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"gosopds/internal/torrent"
)

var digitsRe = regexp.MustCompile(`^\d+$`)

func parseTopicID(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("rutracker: пустая ссылка на тему")
	}
	if digitsRe.MatchString(raw) {
		return raw, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("rutracker: разбор ссылки на тему: %v", err)
	}
	if id := strings.TrimSpace(u.Query().Get("t")); id != "" {
		if digitsRe.MatchString(id) {
			return id, nil
		}
	}
	return "", fmt.Errorf("rutracker: не удалось извлечь id темы из %q", raw)
}

func topicURLFor(raw, topicID string) (string, error) {
	raw = strings.TrimSpace(raw)
	if u, err := url.Parse(raw); err == nil && u.Scheme != "" && u.Host != "" {
		return raw, nil
	}
	return fmt.Sprintf("%s/forum/viewtopic.php?t=%s", defaultBase, topicID), nil
}

type MagnetRef struct {
	Magnet string
	Hash   string
}

var (
	magnetPlainRe  = regexp.MustCompile(`magnet:[^"'\s<>]+`)
	magnetEncRe    = regexp.MustCompile(`magnet%3[aA]%3[fF][^"'\s<>]*`)
	downloadRe     = regexp.MustCompile(`(?:dl|l)\.php\?[^"'\s<>]*\bu=([^"'\s<>]+)`)
	torrentLinkRe  = regexp.MustCompile(`(?:https?://[^\s"'<>]+|(?:\.\./)*)?[\w./-]*dl\.php\?t=\d+[^"'\s<>]*`)
	torrentParamRe = regexp.MustCompile(`(?:dl|l)\.php\?[^"'\s<>]*\bu=([^"'\s<>]+)`)
)

// ExtractMagnets находит magnet-ссылки в HTML темы (прямые, URL-кодированные
// и через download-ссылки rutracker), возвращает их в порядке появления,
// дубликаты по info-hash отсеиваются (сохраняется последнее вхождение).
func ExtractMagnets(html string) []MagnetRef {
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

// ExtractTorrentLinks находит в HTML темы ссылки на .torrent-файл
// (dl.php?t=<id> и download-ссылки с u=...*.torrent) и резолвит их
// относительно URL темы в абсолютные.
func ExtractTorrentLinks(html, topicURL string) []string {
	html = strings.ReplaceAll(html, "&amp;", "&")
	base, err := url.Parse(topicURL)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(raw string, decode bool) {
		raw = strings.TrimRight(raw, `"',;`)
		if decode {
			if d, err := url.QueryUnescape(raw); err == nil {
				raw = d
			}
		}
		if decode && !strings.HasSuffix(strings.ToLower(raw), ".torrent") {
			return
		}
		ref, err := base.Parse(raw)
		if err != nil || (ref.Scheme != "http" && ref.Scheme != "https") {
			return
		}
		u := ref.String()
		if seen[u] {
			return
		}
		seen[u] = true
		out = append(out, u)
	}
	for _, m := range torrentLinkRe.FindAllString(html, -1) {
		add(m, false)
	}
	for _, m := range torrentParamRe.FindAllStringSubmatch(html, -1) {
		add(m[1], true)
	}
	return out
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
