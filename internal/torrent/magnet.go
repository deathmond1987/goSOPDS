package torrent

import (
	"encoding/base32"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
)

const btihPrefix = "urn:btih:"

type Magnet struct {
	InfoHash    string
	DisplayName string
	Trackers    []string
}

func ParseMagnet(raw string) (*Magnet, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("magnet: malformed link: %v", err)
	}
	if u.Scheme != "magnet" {
		return nil, fmt.Errorf("magnet: not a magnet link")
	}
	q := u.Query()
	xt := q.Get("xt")
	if xt == "" {
		return nil, fmt.Errorf("magnet: link without xt (info hash)")
	}
	hash, err := normalizeBTIH(xt)
	if err != nil {
		return nil, err
	}
	return &Magnet{
		InfoHash:    hash,
		DisplayName: q.Get("dn"),
		Trackers:    q["tr"],
	}, nil
}

func normalizeBTIH(xt string) (string, error) {
	if !strings.HasPrefix(strings.ToLower(xt), btihPrefix) {
		return "", fmt.Errorf("magnet: unsupported xt (only urn:btih supported)")
	}
	val := xt[len(btihPrefix):]
	if len(val) == 40 {
		if _, err := hex.DecodeString(val); err == nil {
			return strings.ToLower(val), nil
		}
	}
	if len(val) == 32 {
		raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(val))
		if err == nil && len(raw) == 20 {
			return hex.EncodeToString(raw), nil
		}
	}
	return "", fmt.Errorf("magnet: malformed info hash in xt")
}
