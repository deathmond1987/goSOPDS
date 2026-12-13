package torrent

import (
	"bytes"
	"fmt"
	"sort"
	"strconv"
)

const maxBencodeDepth = 64

func bdecode(data []byte) (any, error) {
	v, rest, err := bdecodeAt(data, 0)
	if err != nil {
		return nil, err
	}
	if len(rest) != 0 {
		return nil, fmt.Errorf("bencode: trailing data")
	}
	return v, nil
}

func bdecodeAt(data []byte, depth int) (any, []byte, error) {
	if len(data) == 0 {
		return nil, nil, fmt.Errorf("bencode: unexpected end of input")
	}
	if depth >= maxBencodeDepth {
		return nil, nil, fmt.Errorf("bencode: nesting too deep")
	}
	switch data[0] {
	case 'i':
		end := bytes.IndexByte(data, 'e')
		if end < 0 {
			return nil, nil, fmt.Errorf("bencode: malformed integer")
		}
		n, err := strconv.ParseInt(string(data[1:end]), 10, 64)
		if err != nil {
			return nil, nil, fmt.Errorf("bencode: malformed integer")
		}
		if end != 1 && data[1] == '0' {
			return nil, nil, fmt.Errorf("bencode: leading zero in integer")
		}
		return n, data[end+1:], nil
	case 'l':
		var out []any
		var err error
		rest := data[1:]
		for len(rest) > 0 && rest[0] != 'e' {
			var v any
			v, rest, err = bdecodeAt(rest, depth+1)
			if err != nil {
				return nil, nil, err
			}
			out = append(out, v)
		}
		if len(rest) == 0 {
			return nil, nil, fmt.Errorf("bencode: unterminated list")
		}
		return out, rest[1:], nil
	case 'd':
		out := map[string]any{}
		rest := data[1:]
		prev := ""
		first := true
		for len(rest) > 0 && rest[0] != 'e' {
			key, rest2, err := bdecodeString(rest)
			if err != nil {
				return nil, nil, fmt.Errorf("bencode: dict key: %v", err)
			}
			if !first && key <= prev {
				return nil, nil, fmt.Errorf("bencode: dict keys not sorted")
			}
			first = false
			prev = key
			var val any
			val, rest2, err = bdecodeAt(rest2, depth+1)
			if err != nil {
				return nil, nil, err
			}
			out[key] = val
			rest = rest2
		}
		if len(rest) == 0 {
			return nil, nil, fmt.Errorf("bencode: unterminated dict")
		}
		return out, rest[1:], nil
	default:
		s, rest, err := bdecodeString(data)
		if err != nil {
			return nil, nil, err
		}
		return s, rest, nil
	}
}

func bdecodeString(data []byte) (string, []byte, error) {
	colon := -1
	for i, c := range data {
		if c == ':' {
			colon = i
			break
		}
		if c < '0' || c > '9' {
			return "", nil, fmt.Errorf("bencode: malformed string")
		}
	}
	if colon < 0 {
		return "", nil, fmt.Errorf("bencode: malformed string")
	}
	n, err := strconv.Atoi(string(data[:colon]))
	if err != nil || n < 0 {
		return "", nil, fmt.Errorf("bencode: malformed string length")
	}
	if colon+1+n > len(data) {
		return "", nil, fmt.Errorf("bencode: truncated string")
	}
	return string(data[colon+1 : colon+1+n]), data[colon+1+n:], nil
}

func bencode(v any) []byte {
	switch t := v.(type) {
	case int:
		return []byte("i" + strconv.Itoa(t) + "e")
	case int64:
		return []byte("i" + strconv.FormatInt(t, 10) + "e")
	case string:
		return []byte(strconv.Itoa(len(t)) + ":" + t)
	case []byte:
		return []byte(strconv.Itoa(len(t)) + ":" + string(t))
	case []any:
		out := []byte{'l'}
		for _, x := range t {
			out = append(out, bencode(x)...)
		}
		return append(out, 'e')
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := []byte{'d'}
		for _, k := range keys {
			out = append(out, bencode(k)...)
			out = append(out, bencode(t[k])...)
		}
		return append(out, 'e')
	}
	panic("bencode: unsupported type")
}
