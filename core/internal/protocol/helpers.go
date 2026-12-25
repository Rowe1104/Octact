package protocol

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"octact/docs/architecture"
)

// ParseStrictJSON decodes a single strict UTF-8 JSON object within limit bytes,
// rejecting BOM, duplicate keys, unpaired surrogates, U+FFFD, non-finite
// numbers and nesting deeper than 32.
func ParseStrictJSON(raw []byte, limit int) (Object, error) {
	return parse(raw, limit)
}

// ValidateMethodPayload validates a business RPC payload against the method's
// frozen schema and cross-field semantic checks.
func ValidateMethodPayload(method string, payload Object) error {
	c, err := loadContract()
	if err != nil {
		return ErrInternal
	}
	base, ok := c.methods[method]
	if !ok {
		return ErrMethod
	}
	paramsDef := c.defs[base+"Params"]
	if paramsDef == nil {
		return ErrInternal
	}
	payloadDef := paramsDef.Properties["payload"]
	if payloadDef == nil {
		return ErrInternal
	}
	if payloadDef.Validate(payload) != nil {
		return ErrParams
	}
	return checkPayload(method, payload)
}

// Definitions returns detached schema nodes for publishing closed tool inputs.
func Definitions() (Object, error) {
	var doc Object
	if err := json.Unmarshal([]byte(architecture.V1()), &doc); err != nil {
		return nil, ErrInternal
	}
	return doc["$defs"].(Object), nil
}

// ErrorCode extracts and validates the v1 error_code from an error object.
func ErrorCode(errObj Object) (Code, bool) {
	if errObj == nil {
		return "", false
	}
	data, ok := errObj["data"].(Object)
	if !ok {
		return "", false
	}
	raw, ok := data["error_code"].(string)
	if !ok {
		return "", false
	}
	code := Code(raw)
	if _, known := code.Number(); !known {
		return "", false
	}
	return code, true
}

func ValidUUIDv7(s string) bool {
	c, err := loadContract()
	return err == nil && c.defs["exec_runParams"].Properties["request_id"].Validate(s) == nil
}

// NewUUIDv7 generates a lowercase RFC 9562 UUIDv7 string using the supplied
// clock (defaulting to time.Now) and crypto/rand.
func NewUUIDv7(now func() time.Time) (string, error) {
	if now == nil {
		now = time.Now
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", ErrInternal
	}
	ms := uint64(max(now().UnixMilli(), 0))
	b[0] = byte(ms >> 40)
	b[1] = byte(ms >> 32)
	b[2] = byte(ms >> 24)
	b[3] = byte(ms >> 16)
	b[4] = byte(ms >> 8)
	b[5] = byte(ms)
	b[6] = (b[6] & 0x0f) | 0x70
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		binary.BigEndian.Uint32(b[0:4]),
		binary.BigEndian.Uint16(b[4:6]),
		binary.BigEndian.Uint16(b[6:8]),
		binary.BigEndian.Uint16(b[8:10]),
		b[10:16],
	), nil
}

func ValidAlias(s string) bool {
	c, err := loadContract()
	return err == nil && c.defs["log_tailInput"].Properties["host"].Validate(s) == nil
}

// ValidFingerprint reports whether s is a canonical 43-char base64url 32-byte
// public key fingerprint / token.
func ValidFingerprint(s string) bool {
	return validToken(s)
}

// ValidPrivateHostPort reports whether s is a valid private/loopback IP:PORT
// literal (IPv4 or bracketed IPv6, port 1..65535, no zone, no hostname).
func ValidPrivateHostPort(s string) bool {
	ap, err := netip.ParseAddrPort(s)
	if err != nil || ap.Port() == 0 || ap.Addr().Zone() != "" {
		return false
	}
	return privateEndpoint(Object{"ip": ap.Addr().String()})
}

// AbsolutePath checks portable spelling only. Providers still enforce approved roots.
func AbsolutePath(p string) bool {
	if !utf8.ValidString(p) || utf8.RuneCountInString(p) > 1024 || strings.ContainsRune(p, utf8.RuneError) || strings.IndexFunc(p, unicode.IsControl) >= 0 {
		return false
	}
	rest := strings.ReplaceAll(p, "\\", "/")
	switch {
	case strings.HasPrefix(p, "/") && !strings.HasPrefix(rest, "//"):
		rest = rest[1:]
	case len(p) >= 3 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && rest[1:3] == ":/":
		rest = rest[3:]
	default:
		return false
	}
	for segment := range strings.SplitSeq(rest, "/") {
		if segment == "." || segment == ".." || rest != "" && segment == "" {
			return false
		}
	}
	return true
}

func ValidTimeout(n json.Number) bool {
	c, err := loadContract()
	return err == nil && c.defs["log_tailInput"].Properties["timeout_ms"].Validate(n) == nil
}

// ValidatePlan checks the read-only projection of a sync transaction.
func ValidatePlan(plan Object) error {
	c, err := loadContract()
	if err != nil {
		return ErrInternal
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		return ErrEncoding
	}
	obj, err := parse(raw, MaxControl)
	if err != nil {
		return err
	}
	fields := c.defs["sync_applyParams"].Properties["payload"].Properties
	if len(obj) != 2 || fields["revision"].Validate(obj["revision"]) != nil || fields["changes"].Validate(obj["changes"]) != nil {
		return ErrRequest
	}
	_, err = checkItems(obj["changes"].([]any))
	return err
}
