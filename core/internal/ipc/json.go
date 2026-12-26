package ipc

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"

	"octact/core/internal/protocol"
)

type Object = protocol.Object

func ParseJSONObject(raw []byte) (Object, error) { return protocol.ParseObject(raw) }

// EncodeJSONObject marshals obj into a strict single UTF-8 JSON object without HTML escaping.
func EncodeJSONObject(obj protocol.Object) ([]byte, error) {
	if obj == nil {
		return nil, protocol.ErrRequest
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(obj); err != nil {
		return nil, protocol.ErrEncoding
	}
	raw := bytes.TrimSuffix(buf.Bytes(), []byte{'\n'})
	if _, err := ParseJSONObject(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// GenerateNonce creates a 32-byte cryptographically random unpadded base64url nonce.
func GenerateNonce() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", protocol.ErrInternal
	}
	s := base64.RawURLEncoding.EncodeToString(raw[:])
	clear(raw[:])
	return s, nil
}

// ValidNonce reports whether s is a strict 32-byte unpadded base64url string (43 chars).
func ValidNonce(s string) bool {
	if len(s) != 43 {
		return false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return err == nil && len(b) == 32
}

// ValidUUIDv7 checks the lowercase UUIDv7 pattern from v1.schema.json.
func ValidUUIDv7(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		case 14:
			if c != '7' {
				return false
			}
		case 19:
			if c != '8' && c != '9' && c != 'a' && c != 'b' {
				return false
			}
		default:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
				return false
			}
		}
	}
	return true
}

// ValidSHA256Hex reports whether s is a 64-character lowercase hex digest.
func ValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// ValidID checks a JSON-RPC or local correlation identifier.
func ValidID(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// ValidTarget checks a local call target ("local" or a valid node alias).
func ValidTarget(s string) bool {
	if s == "local" {
		return true
	}
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

// parseExactUint64 parses a non-negative integer JSON number without fraction or overflow.
func parseExactUint64(v any) (uint64, bool) {
	switch n := v.(type) {
	case json.Number:
		s := string(n)
		if s == "" || strings.ContainsAny(s, ".eE+-") {
			return 0, false
		}
		u, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return 0, false
		}
		return u, true
	case uint64:
		return n, true
	case int:
		if n < 0 {
			return 0, false
		}
		return uint64(n), true
	default:
		return 0, false
	}
}

func exact(o Object, keys ...string) bool {
	if len(o) != len(keys) {
		return false
	}
	for _, k := range keys {
		if _, ok := o[k]; !ok {
			return false
		}
	}
	return true
}
func str(o Object, k string) string    { v, _ := o[k].(string); return v }
func number(o Object, k string) uint64 { v, _ := parseExactUint64(o[k]); return v }
