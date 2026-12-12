package search

import (
	"encoding/binary"
	"fmt"
	"sort"
	"strings"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

type FacetGroup struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

func facetKey(lang, level int, prefix string) string {
	return fmt.Sprintf("%s%d/%d/%s", facetChars, lang, level, prefix)
}

func FacetGroups(tx *bolt.Tx, langCode int, chars string) ([]FacetGroup, error) {
	chars = strings.ToUpper(chars)
	level := len([]rune(chars)) + 1
	if langCode == 0 {
		counts := make(map[string]int)
		for _, lc := range []int{1, 2, 3, 9} {
			gs, err := facetGroups(tx, lc, chars, level)
			if err != nil {
				return nil, err
			}
			for _, g := range gs {
				counts[g.Key] += g.Count
			}
		}
		return sortedGroups(counts), nil
	}
	return facetGroups(tx, langCode, chars, level)
}

func facetGroups(tx *bolt.Tx, langCode int, chars string, level int) ([]FacetGroup, error) {
	if level <= 3 {
		return facetGroupsIndexed(tx, langCode, chars, level)
	}
	return facetGroupsDeep(tx, langCode, chars, level)
}

func facetGroupsIndexed(tx *bolt.Tx, langCode int, chars string, level int) ([]FacetGroup, error) {
	b := tx.Bucket([]byte("chars"))
	base := facetKey(langCode, level, "")
	counts := make(map[string]int)
	c := b.Cursor()
	for k, v := c.Seek([]byte(base)); k != nil && strings.HasPrefix(string(k), base); k, v = c.Next() {
		rest := string(k)[len(base):]
		if len(rest) < 7 || rest[len(rest)-7] != 0 {
			continue
		}
		group := rest[:len(rest)-7]
		if !strings.HasPrefix(group, chars) {
			continue
		}
		counts[group] += len(decodeUIDs(v))
	}
	if n := len([]rune(chars)); n > 0 {
		shallow := facetKey(langCode, n, chars)
		if raw := b.Get([]byte(shallow + "\x00")); len(raw) == 8 {
			total := int(binary.BigEndian.Uint64(raw))
			sum := 0
			for _, count := range counts {
				sum += count
			}
			if exact := total - sum; exact > 0 {
				counts[chars] = exact
			}
		}
	}
	return sortedGroups(counts), nil
}

func facetGroupsDeep(tx *bolt.Tx, langCode int, chars string, level int) ([]FacetGroup, error) {
	cr := []rune(chars)
	anc := facetKey(langCode, 3, string(cr[:3]))
	uids := loadUIDs(tx, "chars", anc+"\x00")
	counts := make(map[string]int)
	for _, uid := range uids {
		bk, ok := store.GetBook(tx, uid)
		if !ok {
			continue
		}
		st := SearchTitle(bk.Title)
		if !strings.HasPrefix(st, chars) {
			continue
		}
		sr := []rune(st)
		end := level
		if end > len(sr) {
			end = len(sr)
		}
		counts[string(sr[:end])]++
	}
	return sortedGroups(counts), nil
}

func sortedGroups(counts map[string]int) []FacetGroup {
	out := make([]FacetGroup, 0, len(counts))
	for key, count := range counts {
		out = append(out, FacetGroup{Key: key, Count: count})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}
