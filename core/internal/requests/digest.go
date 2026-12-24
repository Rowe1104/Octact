package requests

import (
	"crypto/sha256"
	"encoding/json"
	"maps"
	"slices"
	"unicode/utf16"

	"octact/core/internal/protocol"
)

// digest accepts only protocol.Decode output (bounded, finite, unique names,
// well-formed Unicode). The method is compared separately from JCS(payload).
func digest(payload protocol.Object) [32]byte {
	return sha256.Sum256(canonical(nil, payload))
}

func canonical(dst []byte, value any) []byte {
	switch v := value.(type) {
	case protocol.Object:
		names := slices.SortedFunc(maps.Keys(v), func(a, b string) int {
			return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b)))
		})
		dst = append(dst, '{')
		for i, k := range names {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = canonical(append(quote(dst, k), ':'), v[k])
		}
		return append(dst, '}')
	case []any:
		dst = append(dst, '[')
		for i, item := range v {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = canonical(dst, item)
		}
		return append(dst, ']')
	case string:
		return quote(dst, v)
	case json.Number:
		// encoding/json formats finite float64 using ECMAScript thresholds.
		f, _ := v.Float64()
		if f == 0 {
			return append(dst, '0')
		}
		b, _ := json.Marshal(f)
		return append(dst, b...)
	case bool:
		if v {
			return append(dst, "true"...)
		}
		return append(dst, "false"...)
	case nil:
		return append(dst, "null"...)
	default:
		panic("non-wire value")
	}
}

// JCS leaves HTML characters and Unicode line separators unescaped.
func quote(dst []byte, s string) []byte {
	const hex = "0123456789abcdef"
	dst = append(dst, '"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"', '\\':
			dst = append(dst, '\\', c)
		case '\b':
			dst = append(dst, '\\', 'b')
		case '\t':
			dst = append(dst, '\\', 't')
		case '\n':
			dst = append(dst, '\\', 'n')
		case '\f':
			dst = append(dst, '\\', 'f')
		case '\r':
			dst = append(dst, '\\', 'r')
		default:
			if c < 32 {
				dst = append(dst, '\\', 'u', '0', '0', hex[c>>4], hex[c&15])
			} else {
				dst = append(dst, c)
			}
		}
	}
	return append(dst, '"')
}
